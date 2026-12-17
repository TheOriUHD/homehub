package dockersim

import "time"

const (
	day  = 24 * time.Hour
	gib  = 1024.0
	tsGo = "2006/01/02 15:04:05"
	tsSp = "2006-01-02 15:04:05"
	tsMs = "2006-01-02 15:04:05.000"
)

// Apps is the demo's application host: media, files, photos, documents.
func Apps() Host {
	return Host{
		Name: "docker-apps", OS: "Debian GNU/Linux 12 (bookworm)", Kernel: "6.1.0-28-amd64",
		NCPU: 8, MemGB: 31.2,
		Networks: []Network{
			{Name: "proxy", Subnet: "172.20.0.0/16", External: true},
			{Name: "nextcloud_default", Subnet: "172.21.0.0/16"},
			{Name: "immich_default", Subnet: "172.22.0.0/16"},
			{Name: "paperless_default", Subnet: "172.23.0.0/16"},
		},
		ExtraImages:  []string{"nextcloud:29.0.9-apache", "postgres:14-alpine", "<none>"},
		ExtraVolumes: []string{"immich_model-cache-old"},
		Containers: []Container{
			{
				Name: "jellyfin", Image: "jellyfin/jellyfin:10.10.3", Project: "media", Service: "jellyfin",
				Entry: []string{"/jellyfin/jellyfin"}, Env: []string{"TZ=Europe/Berlin", "JELLYFIN_PublishedServerUrl=https://jellyfin.example.net"},
				Ports:    []Port{{Private: 8096, Public: 8096}, {Private: 7359, Type: "udp", Public: 7359}},
				Mounts:   []Mount{{Volume: "media_jellyfin-config", Dest: "/config"}, {Source: "/mnt/tank/media", Dest: "/media", RO: true}},
				Networks: []string{"proxy"}, State: "running", Healthy: true, Up: 9*day + 4*time.Hour,
				CPU: 0.031, MemMB: 1180, TSLayout: tsMs,
				Logs: []string{
					"[{ts} +01:00] [INF] [1] Main: Jellyfin version: 10.10.3",
					"[{ts} +01:00] [INF] [1] Main: Startup complete 0:00:04.8826373",
					"[{ts} +01:00] [INF] [12] Emby.Server.Implementations.ScheduledTasks.TaskManager: Scan Media Library Completed after 1 minute(s) and 12 seconds",
					"[{ts} +01:00] [INF] [31] Jellyfin.Api.Auth.CustomAuthenticationHandler: Authenticated user anna from 192.168.50.64",
					"[{ts} +01:00] [INF] [44] MediaBrowser.MediaEncoding.Transcoding.TranscodeManager: Transcoding using VAAPI (h264 -> h264, 8 Mbit/s)",
					"[{ts} +01:00] [INF] [44] Emby.Server.Implementations.Session.SessionManager: Playback started: \"Arrival\" on Living Room TV",
				},
				Live: []string{
					"[{ts} +01:00] [INF] [52] Emby.Server.Implementations.Session.SessionManager: Playback progress reported: \"Arrival\" 01:12:44",
					"[{ts} +01:00] [INF] [17] Emby.Server.Implementations.HttpServer.WebSocketManager: WS 192.168.50.64 request",
				},
			},
			{
				Name: "nextcloud", Image: "nextcloud:30.0.2-apache", Project: "nextcloud", Service: "app",
				Entry: []string{"/entrypoint.sh"}, Cmd: []string{"apache2-foreground"},
				Env:      []string{"MYSQL_HOST=192.168.50.30", "NEXTCLOUD_TRUSTED_DOMAINS=cloud.example.net", "OVERWRITEPROTOCOL=https"},
				Ports:    []Port{{Private: 80, Public: 8081}},
				Mounts:   []Mount{{Volume: "nextcloud_html", Dest: "/var/www/html"}, {Source: "/mnt/tank/cloud", Dest: "/var/www/html/data"}},
				Networks: []string{"nextcloud_default", "proxy"}, State: "running", Up: 16*day + 2*time.Hour,
				CPU: 0.012, MemMB: 412, TSLayout: "02/Jan/2006:15:04:05 -0700",
				Logs: []string{
					"192.168.50.31 - - [{ts}] \"PROPFIND /remote.php/dav/files/anna/ HTTP/1.1\" 207 1821 \"-\" \"Mozilla/5.0 (Macintosh) mirall/3.14.3\"",
					"192.168.50.31 - - [{ts}] \"GET /ocs/v2.php/apps/notifications/api/v2/notifications HTTP/1.1\" 200 512 \"-\" \"Nextcloud-iOS/5.5.4\"",
					"192.168.50.64 - - [{ts}] \"PUT /remote.php/dav/uploads/ben/web-file-upload-3f2a/0 HTTP/1.1\" 201 0 \"-\" \"Mozilla/5.0\"",
					"192.168.50.31 - - [{ts}] \"GET /status.php HTTP/1.1\" 200 234 \"-\" \"Uptime-Kuma/1.23.15\"",
				},
				Live: []string{
					"192.168.50.31 - - [{ts}] \"PROPFIND /remote.php/dav/files/anna/Documents/ HTTP/1.1\" 207 2410 \"-\" \"Mozilla/5.0 (Macintosh) mirall/3.14.3\"",
					"192.168.50.2 - - [{ts}] \"GET /status.php HTTP/1.1\" 200 234 \"-\" \"Uptime-Kuma/1.23.15\"",
				},
			},
			{
				Name: "vaultwarden", Image: "vaultwarden/server:1.32.5", Project: "vaultwarden", Service: "vaultwarden",
				Entry: []string{"/start.sh"}, Env: []string{"DOMAIN=https://vault.example.net", "SIGNUPS_ALLOWED=false", "WEBSOCKET_ENABLED=true"},
				Ports:    []Port{{Private: 80, Public: 8082}},
				Mounts:   []Mount{{Source: "/opt/stacks/vaultwarden/data", Dest: "/data"}},
				Networks: []string{"proxy"}, State: "running", Healthy: true, Up: 23*day + 7*time.Hour,
				CPU: 0.0018, MemMB: 38, TSLayout: tsMs,
				Logs: []string{
					"[{ts}][vaultwarden][INFO] Rocket has launched from http://0.0.0.0:80",
					"[{ts}][request][INFO] POST /identity/connect/token",
					"[{ts}][response][INFO] (login) POST /identity/connect/token => 200 OK",
					"[{ts}][request][INFO] GET /api/sync",
					"[{ts}][response][INFO] (sync) GET /api/sync?excludeDomains=true => 200 OK",
				},
				Live: []string{"[{ts}][request][INFO] GET /alive", "[{ts}][response][INFO] (alive) GET /alive => 200 OK"},
			},
			{
				Name: "immich-server", Image: "ghcr.io/immich-app/immich-server:v1.122.3", Project: "immich", Service: "immich-server",
				Cmd: []string{"start.sh"}, Env: []string{"DB_HOSTNAME=immich-db", "DB_DATABASE_NAME=immich", "TZ=Europe/Berlin"},
				Ports:    []Port{{Private: 2283, Public: 2283}},
				Mounts:   []Mount{{Source: "/mnt/tank/photos", Dest: "/usr/src/app/upload"}, {Source: "/etc/localtime", Dest: "/etc/localtime", RO: true}},
				Networks: []string{"immich_default", "proxy"}, State: "running", Healthy: true, Up: 4*day + 11*time.Hour,
				CPU: 0.054, MemMB: 1460, TSLayout: "01/02/2006, 3:04:05 PM",
				Logs: []string{
					"[Nest] 7  - {ts}     LOG [Api:Bootstrap] Immich Server is listening on http://[::1]:2283 [v1.122.3] [production]",
					"[Nest] 17  - {ts}     LOG [Microservices:MetadataService] Initialized local reverse geocoder",
					"[Nest] 17  - {ts}     LOG [Microservices:JobService] Queued 214 thumbnail generation jobs",
					"[Nest] 17  - {ts}     LOG [Microservices:SmartInfoService] Encoded 214 assets with CLIP ViT-B-32__openai",
				},
				Live: []string{
					"[Nest] 17  - {ts}     LOG [Microservices:MediaService] Generated thumbnail for IMG_4821.HEIC",
					"[Nest] 17  - {ts}     LOG [Microservices:PersonService] Detected 2 faces in IMG_4822.HEIC",
				},
			},
			{
				Name: "immich-db", Image: "ghcr.io/immich-app/postgres:14-vectorchord0.3.0", Project: "immich", Service: "database",
				Entry: []string{"docker-entrypoint.sh"}, Cmd: []string{"postgres", "-c", "shared_preload_libraries=vchord.so"},
				Env:      []string{"POSTGRES_USER=immich", "POSTGRES_DB=immich", "POSTGRES_INITDB_ARGS=--data-checksums"},
				Ports:    []Port{{Private: 5432}},
				Mounts:   []Mount{{Volume: "immich_pgdata", Dest: "/var/lib/postgresql/data"}},
				Networks: []string{"immich_default"}, State: "running", Healthy: true, Up: 4*day + 11*time.Hour,
				CPU: 0.008, MemMB: 286, TSLayout: tsMs + " MST",
				Logs: []string{
					"{ts} LOG:  database system is ready to accept connections",
					"{ts} LOG:  checkpoint starting: time",
					"{ts} LOG:  checkpoint complete: wrote 1843 buffers (11.2%); 0 WAL file(s) added, 0 removed, 1 recycled",
				},
				Live: []string{"{ts} LOG:  checkpoint starting: time", "{ts} LOG:  checkpoint complete: wrote 212 buffers (1.3%)"},
			},
			{
				Name: "paperless", Image: "ghcr.io/paperless-ngx/paperless-ngx:2.13.5", Project: "paperless", Service: "webserver",
				Entry: []string{"/init"}, Env: []string{"PAPERLESS_URL=https://docs.example.net", "PAPERLESS_OCR_LANGUAGE=deu+eng", "PAPERLESS_TIME_ZONE=Europe/Berlin"},
				Ports:    []Port{{Private: 8000, Public: 8010}},
				Mounts:   []Mount{{Volume: "paperless_data", Dest: "/usr/src/paperless/data"}, {Source: "/mnt/tank/documents", Dest: "/usr/src/paperless/media"}, {Source: "/mnt/tank/scans", Dest: "/usr/src/paperless/consume"}},
				Networks: []string{"paperless_default", "proxy"}, State: "running", Healthy: true, Up: 12*day + 3*time.Hour,
				CPU: 0.009, MemMB: 690, TSLayout: tsMs,
				Logs: []string{
					"[{ts}] [INFO] [paperless.management.consumer] Adding /usr/src/paperless/consume/Scan_2026-12-09.pdf to the task queue.",
					"[{ts}] [INFO] [paperless.consumer] Consuming Scan_2026-12-09.pdf",
					"[{ts}] [INFO] [ocrmypdf._pipeline] page is facing ⇧, rotation appears correct",
					"[{ts}] [INFO] [paperless.consumer] Document 2026-12-09 Stadtwerke Abrechnung consumption finished",
					"[{ts}] [INFO] [paperless.tasks] Sanity checker detected no issues.",
				},
				Live: []string{"[{ts}] [INFO] [celery.beat] Scheduler: Sending due task Check all e-mail accounts (paperless_mail.tasks.process_mail_accounts)"},
			},
			{
				Name: "syncthing", Image: "lscr.io/linuxserver/syncthing:1.28.1", Project: "syncthing", Service: "syncthing",
				Entry: []string{"/init"}, Env: []string{"PUID=1000", "PGID=1000", "TZ=Europe/Berlin"},
				Ports:    []Port{{Private: 8384, Public: 8384}, {Private: 22000, Public: 22000}, {Private: 21027, Public: 21027, Type: "udp"}},
				Mounts:   []Mount{{Source: "/opt/stacks/syncthing/config", Dest: "/config"}, {Source: "/mnt/tank/sync", Dest: "/data"}},
				Networks: []string{"bridge"}, State: "running", Up: 31*day + 5*time.Hour,
				CPU: 0.004, MemMB: 96, TSLayout: tsSp,
				Logs: []string{
					"[KQ7ZB] {ts} INFO: Established secure connection to PHONE-ANNA at 192.168.50.64:22000-192.168.50.21:41352/tcp-client/TLS1.3",
					"[KQ7ZB] {ts} INFO: Device PHONE-ANNA client is \"syncthing v1.28.1\" named \"Pixel 8\"",
					"[KQ7ZB] {ts} INFO: Completed initial scan of sendreceive folder \"Photos\" (photos-anna)",
				},
				Live: []string{"[KQ7ZB] {ts} INFO: Folder \"Notes\" (notes) is now in sync"},
			},
			{
				Name: "homepage", Image: "ghcr.io/gethomepage/homepage:v0.9.13", Project: "homepage", Service: "homepage",
				Entry: []string{"docker-entrypoint.sh"}, Cmd: []string{"node", "server.js"},
				Ports:    []Port{{Private: 3000, Public: 3000}},
				Mounts:   []Mount{{Source: "/opt/stacks/homepage/config", Dest: "/app/config"}, {Source: "/var/run/docker.sock", Dest: "/var/run/docker.sock", RO: true}},
				Networks: []string{"proxy"}, State: "running", Healthy: true, Up: 2*day + 9*time.Hour,
				CPU: 0.0021, MemMB: 118,
				Logs: []string{"  ▲ Next.js 14.2.4", "  - Local:        http://localhost:3000", " ✓ Ready in 412ms", "[{ts}] info: Reading config from /app/config/services.yaml"},
			},
		},
	}
}

// Ops is the demo's operations host: monitoring, git, home automation.
func Ops() Host {
	return Host{
		Name: "docker-ops", OS: "Ubuntu 24.04.1 LTS", Kernel: "6.8.0-49-generic",
		NCPU: 4, MemGB: 15.5,
		Networks: []Network{
			{Name: "monitoring_default", Subnet: "172.24.0.0/16"},
			{Name: "gitea_default", Subnet: "172.25.0.0/16"},
			{Name: "home_default", Subnet: "172.26.0.0/16"},
		},
		ExtraImages: []string{"grafana/grafana:11.2.2", "koenkk/zigbee2mqtt:1.41.0"},
		Containers: []Container{
			{
				Name: "gitea", Image: "gitea/gitea:1.22.4", Project: "gitea", Service: "server",
				Entry: []string{"/usr/bin/entrypoint"}, Cmd: []string{"/bin/s6-svscan", "/etc/s6"},
				Env:      []string{"USER_UID=1000", "GITEA__database__DB_TYPE=sqlite3", "GITEA__server__ROOT_URL=https://git.example.net/"},
				Ports:    []Port{{Private: 3000, Public: 3001}, {Private: 22, Public: 2222}},
				Mounts:   []Mount{{Volume: "gitea_data", Dest: "/data"}, {Source: "/etc/timezone", Dest: "/etc/timezone", RO: true}},
				Networks: []string{"gitea_default"}, State: "running", Up: 18*day + 6*time.Hour,
				CPU: 0.006, MemMB: 214, TSLayout: tsGo,
				Logs: []string{
					"{ts} cmd/web.go:242:runWeb() [I] Starting Gitea on PID: 17",
					"{ts} cmd/web.go:315:listen() [I] Listen: http://0.0.0.0:3000",
					"{ts} ...les/cron/tasks.go:183:RunWithUser() [I] Starting task: update_mirrors",
					"{ts} HTTPRequest [I] router: completed GET /anna/homelab/commits/branch/main for 192.168.50.31:0, 200 OK in 18.4ms",
				},
				Live: []string{"{ts} HTTPRequest [I] router: completed GET /api/healthz for 192.168.50.2:0, 200 OK in 0.9ms"},
			},
			{
				Name: "grafana", Image: "grafana/grafana:11.3.1", Project: "monitoring", Service: "grafana",
				Entry: []string{"/run.sh"}, Env: []string{"GF_SERVER_ROOT_URL=https://grafana.example.net", "GF_AUTH_ANONYMOUS_ENABLED=false"},
				Ports:    []Port{{Private: 3000, Public: 3000}},
				Mounts:   []Mount{{Volume: "monitoring_grafana-data", Dest: "/var/lib/grafana"}},
				Networks: []string{"monitoring_default"}, State: "running", Up: 18*day + 6*time.Hour,
				CPU: 0.011, MemMB: 182,
				Logs: []string{
					"logger=server t={ts} level=info msg=\"HTTP Server Listen\" address=[::]:3000 protocol=http",
					"logger=context userId=1 orgId=1 uname=anna t={ts} level=info msg=\"Request Completed\" method=GET path=/api/dashboards/uid/node status=200",
					"logger=cleanup t={ts} level=info msg=\"Completed cleanup jobs\" duration=21.7ms",
				},
				Live: []string{"logger=infra.usagestats t={ts} level=info msg=\"Usage stats are ready to report\""},
			},
			{
				Name: "prometheus", Image: "prom/prometheus:v2.55.1", Project: "monitoring", Service: "prometheus",
				Entry: []string{"/bin/prometheus"}, Cmd: []string{"--config.file=/etc/prometheus/prometheus.yml", "--storage.tsdb.retention.time=90d"},
				Ports:    []Port{{Private: 9090, Public: 9090}},
				Mounts:   []Mount{{Volume: "monitoring_prometheus-data", Dest: "/prometheus"}, {Source: "/opt/stacks/monitoring/prometheus.yml", Dest: "/etc/prometheus/prometheus.yml", RO: true}},
				Networks: []string{"monitoring_default"}, State: "running", Up: 18*day + 6*time.Hour,
				CPU: 0.024, MemMB: 640,
				Logs: []string{
					"ts={ts} caller=main.go:1158 level=info msg=\"Server is ready to receive web requests.\"",
					"ts={ts} caller=compact.go:576 level=info component=tsdb msg=\"write block\" duration=1.284s",
					"ts={ts} caller=head.go:1376 level=info component=tsdb msg=\"Head GC completed\" duration=48.2ms",
				},
				Live: []string{"ts={ts} caller=checkpoint.go:101 level=info component=tsdb msg=\"Creating checkpoint\""},
			},
			{
				Name: "node-exporter", Image: "prom/node-exporter:v1.8.2", Project: "monitoring", Service: "node-exporter",
				Entry: []string{"/bin/node_exporter"}, Cmd: []string{"--path.rootfs=/host"},
				Mounts:   []Mount{{Source: "/", Dest: "/host", RO: true}},
				Networks: []string{"host"}, Restart: "always", State: "running", Up: 18*day + 6*time.Hour,
				CPU: 0.0016, MemMB: 21,
				Logs: []string{"ts={ts} caller=node_exporter.go:193 level=info msg=\"Starting node_exporter\" version=1.8.2", "ts={ts} caller=tls_config.go:313 level=info msg=\"Listening on\" address=[::]:9100"},
			},
			{
				Name: "mosquitto", Image: "eclipse-mosquitto:2.0.20", Project: "home", Service: "mosquitto",
				Entry: []string{"/docker-entrypoint.sh"}, Cmd: []string{"/usr/sbin/mosquitto", "-c", "/mosquitto/config/mosquitto.conf"},
				Ports:    []Port{{Private: 1883, Public: 1883}},
				Mounts:   []Mount{{Volume: "home_mosquitto-data", Dest: "/mosquitto/data"}, {Source: "/opt/stacks/home/mosquitto.conf", Dest: "/mosquitto/config/mosquitto.conf", RO: true}},
				Networks: []string{"home_default"}, State: "running", Up: 6*day + 22*time.Hour,
				CPU: 0.0009, MemMB: 9,
				Logs: []string{
					"{ts}: mosquitto version 2.0.20 running",
					"{ts}: New client connected from 192.168.50.10:51544 as homeassistant (p2, c1, k60, u'ha').",
					"{ts}: Client zigbee2mqtt closed its connection.",
				},
				Live: []string{"{ts}: New client connected from 172.26.0.3:40122 as zigbee2mqtt (p2, c1, k60, u'z2m')."},
			},
			{
				Name: "zigbee2mqtt", Image: "koenkk/zigbee2mqtt:1.42.0", Project: "home", Service: "zigbee2mqtt",
				Entry: []string{"docker-entrypoint.sh"}, Cmd: []string{"/sbin/tini", "--", "node", "index.js"},
				Env:      []string{"TZ=Europe/Berlin", "ZIGBEE2MQTT_CONFIG_SERIAL_PORT=/dev/ttyUSB0"},
				Ports:    []Port{{Private: 8080, Public: 8080}},
				Mounts:   []Mount{{Volume: "home_z2m-data", Dest: "/app/data"}, {Source: "/run/udev", Dest: "/run/udev", RO: true}},
				Networks: []string{"home_default"}, Restart: "unless-stopped", State: "restarting", ExitCode: 1,
				Up: 40 * time.Minute, CPU: 0.002, MemMB: 18, TSLayout: tsSp,
				Logs: []string{
					"Zigbee2MQTT:info  {ts}: Starting Zigbee2MQTT version 1.42.0 (commit #e3e4a3b)",
					"Zigbee2MQTT:info  {ts}: Starting zigbee-herdsman (3.2.1)",
					"!Zigbee2MQTT:error {ts}: Error while starting zigbee-herdsman",
					"!Zigbee2MQTT:error {ts}: Failed to start zigbee-herdsman",
					"!Zigbee2MQTT:error {ts}: Check https://www.zigbee2mqtt.io/guide/installation/20_zigbee2mqtt-fails-to-start_crashes-runtime.html for possible solutions",
					"!Zigbee2MQTT:error {ts}: Exiting...",
					"!Zigbee2MQTT:error {ts}: Error: Error while opening serialport 'Error: Error: No such file or directory, cannot open /dev/ttyUSB0'",
					"Using '/app/data' as data directory",
					"Zigbee2MQTT:info  {ts}: Starting Zigbee2MQTT version 1.42.0 (commit #e3e4a3b)",
					"!Zigbee2MQTT:error {ts}: Error: Error while opening serialport 'Error: Error: No such file or directory, cannot open /dev/ttyUSB0'",
				},
				Live: []string{
					"Using '/app/data' as data directory",
					"Zigbee2MQTT:info  {ts}: Starting Zigbee2MQTT version 1.42.0 (commit #e3e4a3b)",
					"!Zigbee2MQTT:error {ts}: Error: Error while opening serialport 'Error: Error: No such file or directory, cannot open /dev/ttyUSB0'",
					"!Zigbee2MQTT:error {ts}: Exiting...",
				},
			},
			{
				Name: "watchtower", Image: "containrrr/watchtower:1.7.1",
				Entry: []string{"/watchtower"}, Cmd: []string{"--schedule", "0 0 4 * * *", "--cleanup", "--monitor-only"},
				Env:      []string{"TZ=Europe/Berlin"},
				Ports:    []Port{{Private: 8080}},
				Mounts:   []Mount{{Source: "/var/run/docker.sock", Dest: "/var/run/docker.sock"}},
				Networks: []string{"bridge"}, State: "running", Up: 41 * day,
				CPU: 0.0004, MemMB: 11, TSLayout: time.RFC3339,
				Logs: []string{
					"time=\"{ts}\" level=info msg=\"Watchtower 1.7.1\"",
					"time=\"{ts}\" level=info msg=\"Using no notifications\"",
					"time=\"{ts}\" level=info msg=\"Checking all containers (except explicitly disabled with label)\"",
					"time=\"{ts}\" level=info msg=\"Session done\" Failed=0 Scanned=7 Updated=0 notify=no",
				},
			},
		},
	}
}
