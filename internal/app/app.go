// Package app wires every subsystem together and owns the process lifecycle.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/companion"
	"github.com/TheOriUHD/homehub/helper"
	"github.com/TheOriUHD/homehub/internal/alerting"
	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/backup"
	"github.com/TheOriUHD/homehub/internal/calendar"
	"github.com/TheOriUHD/homehub/internal/config"
	"github.com/TheOriUHD/homehub/internal/convert"
	"github.com/TheOriUHD/homehub/internal/db"
	"github.com/TheOriUHD/homehub/internal/dbdump"
	"github.com/TheOriUHD/homehub/internal/demo"
	"github.com/TheOriUHD/homehub/internal/discovery"
	"github.com/TheOriUHD/homehub/internal/grab"
	"github.com/TheOriUHD/homehub/internal/httpserver"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/adguard"
	"github.com/TheOriUHD/homehub/internal/integrations/amp"
	"github.com/TheOriUHD/homehub/internal/integrations/aperture"
	"github.com/TheOriUHD/homehub/internal/integrations/caddy"
	"github.com/TheOriUHD/homehub/internal/integrations/cloudflared"
	"github.com/TheOriUHD/homehub/internal/integrations/dbsql"
	"github.com/TheOriUHD/homehub/internal/integrations/docker"
	"github.com/TheOriUHD/homehub/internal/integrations/forgejo"
	"github.com/TheOriUHD/homehub/internal/integrations/grafana"
	"github.com/TheOriUHD/homehub/internal/integrations/homeassistant"
	"github.com/TheOriUHD/homehub/internal/integrations/minecraft"
	"github.com/TheOriUHD/homehub/internal/integrations/mongodb"
	"github.com/TheOriUHD/homehub/internal/integrations/moonraker"
	"github.com/TheOriUHD/homehub/internal/integrations/ntfy"
	"github.com/TheOriUHD/homehub/internal/integrations/patchpilot"
	"github.com/TheOriUHD/homehub/internal/integrations/pbs"
	"github.com/TheOriUHD/homehub/internal/integrations/pihole"
	"github.com/TheOriUHD/homehub/internal/integrations/pocketid"
	"github.com/TheOriUHD/homehub/internal/integrations/postgresql"
	"github.com/TheOriUHD/homehub/internal/integrations/prometheus"
	"github.com/TheOriUHD/homehub/internal/integrations/proxmox"
	"github.com/TheOriUHD/homehub/internal/integrations/switchui"
	"github.com/TheOriUHD/homehub/internal/integrations/tailscale"
	"github.com/TheOriUHD/homehub/internal/integrations/truenas"
	"github.com/TheOriUHD/homehub/internal/integrations/unraid"
	"github.com/TheOriUHD/homehub/internal/integrations/uptimekuma"
	"github.com/TheOriUHD/homehub/internal/jobs"
	"github.com/TheOriUHD/homehub/internal/metrics"
	"github.com/TheOriUHD/homehub/internal/notify"
	"github.com/TheOriUHD/homehub/internal/push"
	"github.com/TheOriUHD/homehub/internal/pve"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/signals"
	"github.com/TheOriUHD/homehub/internal/sshpin"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/telegram"
	"github.com/TheOriUHD/homehub/internal/term"
	"github.com/TheOriUHD/homehub/internal/vault"
	"github.com/TheOriUHD/homehub/internal/version"
	"github.com/TheOriUHD/homehub/internal/ws"
	"github.com/TheOriUHD/homehub/web"
)

// Run boots HomeHub and blocks until ctx is cancelled.
func Run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	logger.Info("starting HomeHub", "version", version.Version, "data_dir", cfg.DataDir)

	// Only believe X-Forwarded-For / X-Real-Ip from configured reverse proxies;
	// with none set (the default) the client IP is the direct socket peer.
	api.SetTrustedProxies(cfg.TrustedProxies)
	if len(cfg.TrustedProxies) > 0 {
		logger.Info("trusting reverse-proxy headers", "networks", len(cfg.TrustedProxies))
	}

	// Connect first: it is the step that waits for a database still starting
	// (a container or postgresql.service racing the app at boot). Migrating
	// first would fail on the very first refused connection and never reach
	// the wait.
	pool, err := db.Connect(ctx, cfg.DatabaseURL, logger)
	if err != nil {
		return err
	}
	defer pool.Close()
	if cfg.Demo {
		// The demo's database is its own and starts from nothing every time;
		// a database that holds anything else is refused, never wiped.
		logger.Warn("demo mode: read-only, simulated systems, database wiped on start")
		if err := demo.Reset(ctx, cfg.DatabaseURL, logger); err != nil {
			return err
		}
	}
	if err := db.Migrate(ctx, cfg.DatabaseURL, logger); err != nil {
		return err
	}

	st := store.New(pool)
	// Register the store as the trust-on-first-use host-key backend for the
	// interactive SSH bridges (terminal / docker / minecraft).
	sshpin.Configure(st)
	v, err := vault.Open(pool, cfg.DataDir, cfg.MasterKey, logger)
	if err != nil {
		return err
	}
	if err := rbac.EnsureSystemRoles(ctx, st); err != nil {
		return err
	}

	settingsSvc := settings.New(st)
	auditSvc := audit.New(st, logger)
	engine := rbac.NewEngine(st)
	authSvc := auth.New(st, v, auditSvc, settingsSvc, logger)
	authSvc.UseSetupGate(auth.NewSetupGate(cfg.DataDir, logger))
	if n, err := st.CountUsers(ctx); err == nil && n == 0 && !cfg.Demo {
		// Print the token now, so it is in the log the admin is already
		// watching while the service starts.
		if err := authSvc.SetupGate().Ensure(); err != nil {
			return fmt.Errorf("prepare setup token: %w", err)
		}
	}
	jobEngine := jobs.New(st, logger, 4)
	// Anything still "running" belongs to the process that just stopped; its
	// worker is gone, so the row would otherwise read as running forever.
	if n, err := jobEngine.RecoverInterrupted(ctx); err != nil {
		logger.Error("failing interrupted jobs", "error", err)
	} else if n > 0 {
		logger.Warn("marked jobs interrupted by restart as failed", "count", n)
	}
	configureJobKinds(jobEngine)
	registerMaintenance(jobEngine, st, settingsSvc, logger)

	hub := ws.NewHub(logger, func(ctx context.Context, userID uuid.UUID, viewAsRole *uuid.UUID, topic string) bool {
		return authorizeTopic(ctx, engine, st, userID, viewAsRole, topic)
	}, func(ctx context.Context, userID uuid.UUID, viewAsRole *uuid.UUID, resource string) bool {
		ok, err := engine.Can(ctx, rbac.Principal{UserID: userID, ViewAsRole: viewAsRole}, resource, rbac.LevelView)
		return err == nil && ok
	})

	metricsSvc := metrics.New(st, settingsSvc.MetricsRetention, logger)
	jobEngine.Register("metrics.maintenance", func(ctx context.Context, _ json.RawMessage) error {
		return metricsSvc.RunMaintenance(ctx)
	})
	termMgr := term.NewManager()

	pushSvc := push.NewService(st, settingsSvc, v, logger)
	notifySvc := notify.New(st, hub, v, logger)
	notifySvc.SetPush(pushSvc)
	notifySvc.SetEnqueue(func(ctx context.Context, payload notify.DeliveryPayload) {
		if _, err := jobEngine.Enqueue(ctx, "notify.deliver", payload); err != nil {
			logger.Error("enqueue channel delivery", "error", err)
		}
	})
	jobEngine.Register("notify.deliver", notifySvc.Deliver)

	evaluator := alerting.NewEvaluator(st, notifySvc,
		func(ctx context.Context, userID uuid.UUID, resource string) bool {
			ok, err := engine.VisibleUnder(ctx, rbac.Principal{UserID: userID}, resource)
			return err == nil && ok
		}, logger)
	jobEngine.Register("alerts.evaluate", func(ctx context.Context, _ json.RawMessage) error {
		return evaluator.Run(ctx)
	})

	manager := integration.NewManager(st, v, metricsSvc, hub, logger)
	manager.Register(proxmox.Driver{})
	manager.Register(docker.Driver{})
	manager.Register(pihole.Driver{})
	manager.Register(adguard.Driver{})
	manager.Register(homeassistant.Driver{})
	manager.Register(dbsql.Driver{})
	manager.Register(mongodb.Driver{})
	manager.Register(truenas.Driver{})
	manager.Register(amp.Driver{})
	manager.Register(tailscale.Driver{})
	manager.Register(caddy.Driver{})
	manager.Register(aperture.Driver{})
	manager.Register(moonraker.Driver{})
	manager.Register(pbs.Driver{})
	manager.Register(postgresql.Driver{})
	manager.Register(unraid.Driver{})
	manager.Register(forgejo.Driver{})
	manager.Register(prometheus.Driver{})
	manager.Register(grafana.Driver{})
	manager.Register(uptimekuma.Driver{})
	manager.Register(ntfy.Driver{})
	manager.Register(pocketid.Driver{})
	manager.Register(cloudflared.Driver{})
	manager.Register(switchui.Driver{Store: st, Logger: logger})
	mcRegistry := minecraft.NewRegistry(st, v, logger)
	mcRegistry.Publish = func(instanceID uuid.UUID, resource string, event string, data any) {
		// Coarse subscribe topic (the network), but delivered only to clients
		// with view on the specific server — no sibling-server console leak.
		hub.PublishScoped("integration:"+minecraft.TypeID+"/"+instanceID.String(), resource,
			map[string]any{"event": event, "data": data})
	}
	// Companion connects/disconnects nudge the supervisor so the status
	// badge follows within a second instead of the next poll or backoff.
	mcRegistry.StatusChanged = manager.Kick
	manager.Register(minecraft.Driver{Registry: mcRegistry})

	// PatchPilot: agentless SSH update manager. Local-only driver; the
	// registry owns onboarding, runs, and the per-fleet orchestrator key.
	ppRegistry := patchpilot.NewRegistry(st, v, logger)
	ppRegistry.SetJobs(jobEngine)
	ppRegistry.PVE = func(id uuid.UUID) (*pve.Client, error) {
		conn, err := manager.Connection(id)
		if err != nil {
			return nil, err
		}
		pc, ok := conn.(*proxmox.Conn)
		if !ok {
			return nil, errors.New("that integration is not Proxmox")
		}
		return pc.Client, nil
	}
	ppRegistry.Publish = func(instanceID uuid.UUID, event string, data any) {
		hub.Publish("integration:"+patchpilot.TypeID+"/"+instanceID.String(),
			map[string]any{"event": event, "data": data})
	}
	manager.Register(patchpilot.Driver{Registry: ppRegistry})
	_ = st.RecoverPatchpilotRuns(ctx)
	registerPatchpilotJobs(jobEngine, st, ppRegistry, logger)
	manager.StatusChanged = statusNotifier(engine, notifySvc)
	registerTailscaleRenewal(jobEngine, st, v, manager, engine, notifySvc, logger)

	// Signals: the global notification stream. Collectors sweep every system
	// once a minute (each on its own cadence) and reconcile what they see.
	signalsSvc := signals.NewService(st, hub.Publish, logger)
	signals.RegisterBuiltins(signalsSvc, signals.Deps{Store: st, Manager: manager})
	// All-clears that have held long enough go out with the sweep; the API
	// server that announces them is built further down, so the job takes it
	// through a hook.
	var flushRecoveries, flushDigest func(context.Context)
	jobEngine.Register("signals.sweep", func(ctx context.Context, _ json.RawMessage) error {
		signalsSvc.Sweep(ctx)
		if flushRecoveries != nil {
			flushRecoveries(ctx)
		}
		if flushDigest != nil {
			flushDigest(ctx)
		}
		_, _ = st.PruneSignals(ctx, 30*24*time.Hour)
		_, _ = st.PruneNoticeQueue(ctx, 30*24*time.Hour)
		return nil
	})

	docker.RegisterJobs(func(kind string, fn func(ctx context.Context, payload json.RawMessage) error) {
		jobEngine.Register(kind, fn)
	}, docker.JobDeps{
		Conn: func(id uuid.UUID) (*docker.Conn, error) {
			conn, err := manager.Connection(id)
			if err != nil {
				return nil, err
			}
			dc, ok := conn.(*docker.Conn)
			if !ok {
				return nil, fmt.Errorf("integration %s is not a docker host", id)
			}
			return dc, nil
		},
		RegistryAuth: func(ctx context.Context, instID uuid.UUID, reference string) string {
			host := docker.RegistryHost(reference)
			index := map[string]string{}
			if _, err := st.GetSettingInto(ctx, "docker_registries_"+instID.String(), &index); err != nil {
				return ""
			}
			username, ok := index[host]
			if !ok {
				return ""
			}
			secret, err := v.Open(ctx, "integration:"+instID.String(), "registry:"+host)
			if err != nil {
				return ""
			}
			return docker.EncodeRegistryAuth(username, string(secret), host)
		},
		Notify: func(ctx context.Context, userID uuid.UUID, severity, title, body, resource string) {
			notifySvc.Notify(ctx, userID, severity, title, body, resource, "docker.job")
		},
	})

	// A PatchPilot run that was in flight when the last process stopped is
	// still "running" in the history; close it out so it reads honestly and
	// cannot look like a run that never ends.
	if err := st.RecoverPatchpilotRuns(ctx); err != nil {
		logger.Error("recovering interrupted patchpilot runs failed", "error", err)
	}
	// A run whose reboot took HomeHub down with it is finished, not failed.
	ppRegistry.ResumeRebootHandoffs(ctx)

	backupSvc := backup.NewService(st, v, cfg.DatabaseURL, cfg.DataDir, logger)
	if n, err := st.SweepStaleBackupRuns(ctx); err != nil {
		logger.Error("sweeping stale backup runs failed", "error", err)
	} else if n > 0 {
		logger.Warn("marked interrupted backup runs as failed", "count", n)
	}
	backupSvc.RequestRestart = func() {
		logger.Warn("restart requested after restore")
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}
	jobEngine.Register("backup.app", func(ctx context.Context, payload json.RawMessage) error {
		var p backup.JobPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		archive, err := backupSvc.RunAppBackup(ctx, p.TargetID)
		if p.UserID != uuid.Nil {
			if err != nil {
				notifySvc.Notify(ctx, p.UserID, "error", "Backup failed", err.Error(), api.ResBackups, "security")
			} else {
				notifySvc.Notify(ctx, p.UserID, "success", "Backup completed", archive, api.ResBackups, "security")
			}
		}
		return err
	})
	dumpSvc := dbdump.New(st, v, backupSvc, logger)
	dumpSvc.Notify = func(ctx context.Context, userID uuid.UUID, severity, title, body string) {
		notifySvc.Notify(ctx, userID, severity, title, body, api.ResBackups, "security")
	}
	jobEngine.Register("db.dump", dumpSvc.Run)
	jobEngine.Register("backup.restore", func(ctx context.Context, payload json.RawMessage) error {
		var p backup.JobPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		err := backupSvc.Restore(ctx, p.TargetID, p.Path)
		if err != nil && p.UserID != uuid.Nil {
			notifySvc.Notify(ctx, p.UserID, "error", "Restore failed", err.Error(), api.ResBackups, "security")
		}
		return err
	})

	// Universal file converter: runs untrusted uploads through ffmpeg/
	// ImageMagick/libraw/pandoc sandboxed (dropped to nobody as root, in a
	// namespace sandbox otherwise; refused if neither works). One job per batch
	// (never retried), an hourly reaper, and a startup sweep of interrupted work.
	convertSvc := convert.NewService(st, cfg.DataDir, logger,
		func(userID uuid.UUID, topic string, data any) { hub.PublishUser(userID, topic, data) },
		func(ctx context.Context, kind string, payload any) error {
			_, err := jobEngine.EnqueueOnce(ctx, kind, payload)
			return err
		})
	jobEngine.Register(convert.JobKindBatch, convertSvc.RunBatch)
	jobEngine.Register(convert.JobKindCleanup, convertSvc.RunCleanup)
	convertSvc.SweepOnStartup(ctx)

	// Link downloader: yt-dlp / gallery-dl behind a guarded loopback proxy,
	// then ffmpeg to make every file phone-ready. It runs its own small worker
	// pool so a paste of many links cannot starve the shared job workers.
	grabSvc, err := grab.NewService(st, cfg.DataDir, logger,
		func(userID uuid.UUID, topic string, data any) { hub.PublishUser(userID, topic, data) })
	if err != nil {
		logger.Error("downloader unavailable", "error", err)
	} else {
		defer grabSvc.Close()
		grabSvc.RedditCookies = func(ctx context.Context) string {
			l, _ := grab.LoadRedditLogin(ctx, v)
			return l.Cookies
		}
		grabSvc.XCookies = func(ctx context.Context) string {
			l, _ := grab.LoadXLogin(ctx, v)
			return l.Cookies
		}
		grabSvc.Start(ctx)
	}

	apiServer := api.NewServer(st, authSvc, engine, auditSvc, settingsSvc, jobEngine, hub, v,
		manager, metricsSvc, termMgr, backupSvc, mcRegistry, ppRegistry, convertSvc, companion.FS(), cfg.DataDir, logger)
	if grabSvc != nil {
		apiServer.SetGrab(grabSvc)
	}
	apiServer.SetDemo(cfg.Demo)

	// Calendar: local + CalDAV + ICS/trash feeds; upstreams re-sync on a
	// 15-minute cadence.
	calendarSvc := calendar.NewService(st, v, logger)
	apiServer.SetCalendar(calendarSvc)
	jobEngine.Register("calendar.sync", func(ctx context.Context, _ json.RawMessage) error {
		calendarSvc.SyncAll(ctx)
		// An upstream change is a change: a CalDAV event moved on someone's
		// phone should land on an open calendar here without a reload.
		hub.Publish("calendar", map[string]any{"event": "changed"})
		return nil
	})

	// Telegram bridge: linked chats talk to the assistant. The bot reads its
	// token from the vault and its switch from settings on every reload.
	tgBot := &telegram.Bot{
		Store:  st,
		Runner: apiServer,
		Logger: logger,
		TokenFn: func(ctx context.Context) string {
			raw, err := v.Open(ctx, "telegram", "bot-token")
			if err != nil {
				return ""
			}
			return string(raw)
		},
		EnabledFn: func(ctx context.Context) bool { return settingsSvc.Telegram(ctx) },
	}
	apiServer.SetTelegramBot(tgBot)
	apiServer.SetPush(pushSvc)
	tgBot.Reload(ctx)

	// Signals push to Telegram: warning/critical firings, escalations, and
	// their recoveries go to every linked chat whose user has the signals
	// surface visible. The gate, the narrator and the delivery live in the
	// API server, which owns the bot and the model.
	signalsSvc.SetNotifier(apiServer.HandleSignalEvent)
	flushRecoveries = apiServer.FlushRecoveries
	flushDigest = apiServer.FlushDigest
	handler := httpserver.Handler(httpserver.Deps{
		DataDir:  cfg.DataDir,
		Logger:   logger,
		Auth:     authSvc,
		API:      apiServer,
		Hub:      hub,
		Settings: settingsSvc,
		Term:     termMgr,
		MC:       mcRegistry,
		UI:       web.UI(),
		Helper:   helper.FS(),
		Demo:     cfg.Demo,
	})
	server := httpserver.NewServer(cfg.HTTPAddr, handler)

	jobsCtx, stopJobs := context.WithCancel(context.Background())
	defer stopJobs()
	jobEngine.Start(jobsCtx)
	go apiServer.RunLandingProbes(jobsCtx)
	go apiServer.RunLandingUptime(jobsCtx)
	go apiServer.RunProactive(jobsCtx)
	go apiServer.RunSFTP(jobsCtx)
	if err := ensureMaintenanceSchedule(ctx, st); err != nil {
		logger.Warn("could not ensure maintenance schedule", "error", err)
	}
	if cfg.Demo {
		if err := demo.Seed(ctx, st, v, noApply{}, logger); err != nil {
			return err
		}
	}
	if err := manager.Start(ctx); err != nil {
		return err
	}
	defer manager.Stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	// Bonjour: the apps find this server on the LAN as _homehub._tcp.
	// HOMEHUB_MDNS=off turns it off; HOMEHUB_NAME names the instance.
	if !cfg.Demo && !strings.EqualFold(os.Getenv("HOMEHUB_MDNS"), "off") {
		if port := listenPort(cfg.HTTPAddr); port > 0 {
			info := discovery.Info{Port: port, TXT: func() []string {
				return advertTXT(os.Getenv("HOMEHUB_ADVERTISE_URL"), settingsSvc.AppURL(context.Background()), os.Getenv("HOMEHUB_NAME"))
			}}
			if _, err := discovery.Start(ctx, info, logger); err != nil {
				logger.Warn("local discovery (mDNS) unavailable", "error", err)
			} else {
				logger.Info("announcing on the LAN", "service", discovery.Service, "port", port)
			}
		}
	}

	select {
	case err := <-errCh:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
	stopJobs()
	jobEngine.Wait()
	return nil
}

// authorizeTopic maps WebSocket topics onto permission checks. Unknown
// topics are denied.
func authorizeTopic(ctx context.Context, engine *rbac.Engine, st *store.Store, userID uuid.UUID, viewAsRole *uuid.UUID, topic string) bool {
	principal := rbac.Principal{UserID: userID, ViewAsRole: viewAsRole}
	switch {
	case topic == "notifications":
		// Personal inbox — delivered per-user, identity is the authorization.
		return true
	case topic == "assistant.proactive":
		// Messages the assistant started for this user, delivered per-user via
		// PublishUser; identity is the authorization.
		return true
	case topic == "agent":
		// What the assistant just changed, delivered per-user via PublishUser
		// — it only ever describes that user's own actions.
		return true
	case topic == "calendar":
		// Calendars are not permissioned per user (the REST handlers gate on
		// identity alone), so the live stream matches: anyone signed in who
		// can read a calendar hears when one changes.
		return true
	case topic == "convert", topic == api.GrabTopic, topic == api.ProactiveTopic:
		// Personal converter and downloader progress, and messages the
		// assistant started on its own — delivered per-user via PublishUser.
		return true
	case topic == "signals":
		// The global signal stream — one homelab, one truth; identity is the
		// authorization, UNLESS the signals surface is hidden for this user
		// (per-user or all-their-roles), in which case they get no live pushes.
		hidden, err := st.SignalsHiddenForUser(ctx, userID)
		return err == nil && !hidden
	case topic == "health":
		ok, err := engine.Can(ctx, principal, api.ResHealth, rbac.LevelView)
		return err == nil && ok
	case topic == "integrations":
		// Admin surface: the integrations management page.
		ok, err := engine.Can(ctx, principal, api.ResIntegrations, rbac.LevelConfigure)
		return err == nil && ok
	case strings.HasPrefix(topic, "integration:"), strings.HasPrefix(topic, "metrics:"):
		// Instance topics carry the resource path after the colon.
		_, resource, _ := strings.Cut(topic, ":")
		ok, err := engine.VisibleUnder(ctx, principal, resource)
		return err == nil && ok
	default:
		return false
	}
}

// statusNotifier turns integration status edges into notifications for every
// user who can see the instance. The reconnect loop cycles
// connecting→unreachable on every retry, so notifications key off the last
// *notified* state per instance — one alert per outage, one per recovery.
func statusNotifier(engine *rbac.Engine, notifySvc *notify.Service) func(integration.Instance, integration.Status, integration.Status, string) {
	var mu sync.Mutex
	lastNotified := map[uuid.UUID]integration.Status{}

	return func(inst integration.Instance, from, to integration.Status, message string) {
		if to != integration.StatusUnreachable && to != integration.StatusConnected {
			return
		}
		mu.Lock()
		previous := lastNotified[inst.ID]
		if to == integration.StatusConnected && previous == "" {
			// First successful connect this process: remember it silently so a
			// later drop notifies, without announcing every app restart.
			lastNotified[inst.ID] = to
			mu.Unlock()
			return
		}
		// Outage alerts fire only on an observed drop (last notified state was
		// connected) — never for instances that merely failed to connect at
		// boot or are waiting to be paired. Their state is on the Systems page.
		shouldNotify := (to == integration.StatusUnreachable && previous == integration.StatusConnected) ||
			(to == integration.StatusConnected && previous == integration.StatusUnreachable)
		if shouldNotify {
			lastNotified[inst.ID] = to
		}
		mu.Unlock()
		if !shouldNotify {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		severity, title := "error", inst.Name+" is unreachable"
		body := message
		eventType := "integration.unreachable"
		if to == integration.StatusConnected {
			severity, title = "success", inst.Name+" is back online"
			body = ""
			eventType = "integration.recovered"
		}
		notifySvc.NotifyResourceViewers(ctx, inst.ResourcePath(),
			func(ctx context.Context, userID uuid.UUID) bool {
				ok, err := engine.VisibleUnder(ctx, rbac.Principal{UserID: userID}, inst.ResourcePath())
				return err == nil && ok
			}, severity, title, body, eventType)
	}
}

// configureJobKinds sets the time limit and "one at a time per target" rule
// for the kinds that need more than the defaults (an hour, no dedup).
// Scheduled kinds are deduplicated per schedule by the engine itself.
func configureJobKinds(e *jobs.Engine) {
	// Backups stream a full database dump and the data dir to a remote
	// target; restores replay it. Two of either for the same target at once
	// only fight over the same files.
	e.Configure("backup.app", jobs.KindOptions{Timeout: 3 * time.Hour, DedupKey: jobs.TargetKey("targetId")})
	e.Configure("backup.restore", jobs.KindOptions{Timeout: 3 * time.Hour, DedupKey: jobs.TargetKey()})
	e.Configure("db.dump", jobs.KindOptions{Timeout: 3 * time.Hour, DedupKey: jobs.TargetKey("integrationId", "database", "targetId")})
	// A pull/recreate/redeploy of the same container or stack while one is
	// in flight would race the first one's container swap.
	dockerTarget := jobs.TargetKey("integrationId", "container", "project", "reference")
	for _, kind := range []string{docker.JobPull, docker.JobRecreate, docker.JobRedeploy} {
		e.Configure(kind, jobs.KindOptions{Timeout: time.Hour, DedupKey: dockerTarget})
	}
	// One batch can hold many videos at up to 15 minutes each; the per-file
	// limits inside the converter are the real bound.
	e.Configure(convert.JobKindBatch, jobs.KindOptions{Timeout: 12 * time.Hour})
	// Delivery hits one external webhook, mail server or bot, none of which
	// set their own deadline; five minutes is far past any healthy send.
	e.Configure("notify.deliver", jobs.KindOptions{Timeout: 5 * time.Minute})
}

// registerMaintenance binds the recurring housekeeping job.
func registerMaintenance(engine *jobs.Engine, st *store.Store, settingsSvc *settings.Service, logger *slog.Logger) {
	engine.Register("maintenance.cleanup", func(ctx context.Context, _ json.RawMessage) error {
		if n, err := st.CleanupSessions(ctx); err != nil {
			return fmt.Errorf("cleanup sessions: %w", err)
		} else if n > 0 {
			logger.Info("pruned sessions", "count", n)
		}
		if n, err := st.PruneJobs(ctx, 30*24*time.Hour); err != nil {
			return fmt.Errorf("prune jobs: %w", err)
		} else if n > 0 {
			logger.Info("pruned job history", "count", n)
		}
		// Web assistant conversations are per-app-session; a closed app's
		// conversation id never returns, so its rows are unreachable. The
		// Telegram thread is read as a window of the newest 30 messages;
		// 200 leaves room for that window to grow without a schema change.
		if n, err := st.PruneAssistantMessages(ctx, 7*24*time.Hour, 200); err != nil {
			return fmt.Errorf("prune assistant messages: %w", err)
		} else if n > 0 {
			logger.Info("pruned assistant messages", "count", n)
		}
		// Reporting history ages out so a fault that returns months later is
		// announced as news, rather than being mistaken for a repeat.
		if n, err := st.PruneSignalNotices(ctx, 14*24*time.Hour); err != nil {
			return fmt.Errorf("prune signal notices: %w", err)
		} else if n > 0 {
			logger.Info("pruned signal notices", "count", n)
		}
		if n, err := st.PruneSentNotices(ctx, 30*24*time.Hour); err != nil {
			return fmt.Errorf("prune sent notices: %w", err)
		} else if n > 0 {
			logger.Info("pruned sent notices", "count", n)
		}
		if n, err := st.PruneNotifications(ctx, 30*24*time.Hour); err != nil {
			return fmt.Errorf("prune notifications: %w", err)
		} else if n > 0 {
			logger.Info("pruned notifications", "count", n)
		}
		// History that otherwise grows for the life of the install: the
		// audit trail and PatchPilot runs with their captured apt/dnf output.
		// Windows are admin settings (defaults 365 and 90 days).
		auditKeep, patchpilotKeep := settingsSvc.HistoryRetention(ctx)
		if n, err := st.PruneAudit(ctx, auditKeep); err != nil {
			return fmt.Errorf("prune audit log: %w", err)
		} else if n > 0 {
			logger.Info("pruned audit log past retention", "count", n, "days", int(auditKeep.Hours()/24))
		}
		if n, err := st.PrunePatchpilotRuns(ctx, patchpilotKeep); err != nil {
			return fmt.Errorf("prune patchpilot runs: %w", err)
		} else if n > 0 {
			logger.Info("pruned patchpilot run history", "count", n, "days", int(patchpilotKeep.Hours()/24))
		}
		return nil
	})
}

func ensureMaintenanceSchedule(ctx context.Context, st *store.Store) error {
	next, err := jobs.NextRun("13 3 * * *", time.Now())
	if err != nil {
		return err
	}
	if err := st.EnsureSchedule(ctx, "System maintenance", "maintenance.cleanup", map[string]any{}, "13 3 * * *", next); err != nil {
		return err
	}
	next, err = jobs.NextRun("23 * * * *", time.Now())
	if err != nil {
		return err
	}
	if err := st.EnsureSchedule(ctx, "Tailscale token renewal", "tailscale.renew", map[string]any{}, "23 * * * *", next); err != nil {
		return err
	}
	next, err = jobs.NextRun("*/5 * * * *", time.Now())
	if err != nil {
		return err
	}
	if err := st.EnsureSchedule(ctx, "Metric rollups", "metrics.maintenance", map[string]any{}, "*/5 * * * *", next); err != nil {
		return err
	}
	next, err = jobs.NextRun("17 * * * *", time.Now())
	if err != nil {
		return err
	}
	if err := st.EnsureSchedule(ctx, "Conversion cleanup", convert.JobKindCleanup, map[string]any{}, "17 * * * *", next); err != nil {
		return err
	}
	next, err = jobs.NextRun("* * * * *", time.Now())
	if err != nil {
		return err
	}
	if err := st.EnsureSchedule(ctx, "Alert evaluation", "alerts.evaluate", map[string]any{}, "* * * * *", next); err != nil {
		return err
	}
	next, err = jobs.NextRun("* * * * *", time.Now())
	if err != nil {
		return err
	}
	if err := st.EnsureSchedule(ctx, "PatchPilot due check", "patchpilot.check", map[string]any{}, "* * * * *", next); err != nil {
		return err
	}
	next, err = jobs.NextRun("* * * * *", time.Now())
	if err != nil {
		return err
	}
	if err := st.EnsureSchedule(ctx, "Signals sweep", "signals.sweep", map[string]any{}, "* * * * *", next); err != nil {
		return err
	}
	next, err = jobs.NextRun("*/15 * * * *", time.Now())
	if err != nil {
		return err
	}
	return st.EnsureSchedule(ctx, "Calendar sync", "calendar.sync", map[string]any{}, "*/15 * * * *", next)
}

// listenPort is the TCP port of a listen address such as ":8080".
func listenPort(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// noApply leaves opening the seeded integrations to the manager's start.
type noApply struct{}

func (noApply) Apply(context.Context, uuid.UUID) {}

// advertTXT builds the Bonjour TXT record. The URL clients should use is
// HOMEHUB_ADVERTISE_URL (the reverse-proxied https address), else the App
// URL when it is not loopback; scheme follows it. Without either, clients
// reach this listener directly over http.
func advertTXT(advertise, appURL, name string) []string {
	target := ""
	for _, u := range []string{advertise, appURL} {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if p, err := url.Parse(u); err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != "" && !loopbackURL(u) {
			target = u
			break
		}
	}
	scheme := "http"
	if target != "" {
		p, _ := url.Parse(target)
		scheme = p.Scheme
	}
	txt := []string{"version=" + version.Version, "scheme=" + scheme, "path=/"}
	if name = strings.TrimSpace(name); name != "" {
		txt = append(txt, "name="+name)
	}
	if target != "" {
		txt = append(txt, "url="+target)
	}
	return txt
}

// loopbackURL reports whether a URL points at this machine only.
func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return true
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
