// Package mcsim is a simulated HomeHub Minecraft companion: the Go stand-in
// for the Java plugin in companion/, speaking the same wire protocol
// (internal/integrations/minecraft/protocol.go) over HomeHub's own agent
// WebSocket. It pairs with a 6-digit code once, keeps the issued token, and
// from then on says hello, backfills a startup log, streams players, a
// status snapshot every five seconds and the odd console line, and answers
// pings, commands and player-detail requests.
//
// The demo uses it to put a small network (a Velocity proxy, a lobby and a
// survival server, all invented) behind the real minecraft integration.
// Nothing here talks to a real Minecraft server.
package mcsim

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integrations/minecraft"
)

// CompanionVersion is what the simulated plugin reports.
const CompanionVersion = "0.1.0"

// Server describes one simulated member of the network.
type Server struct {
	Label     string // the label chosen when the pairing code was issued
	Name      string // the server's own name (serverName in pair/hello)
	Loader    string // velocity | paper | fabric | …
	McVersion string
	Max       int
	HeapMaxMB float64
	HeapMB    float64 // typical heap in use
	TPS       float64 // 0 for a proxy
	MSPT      float64
	World     string   // level name; "" for a proxy
	Seed      int64    // world seed shown in the startup log
	Players   []string // who is online here
	// Downstream lists the backends a proxy fronts, with their players.
	Downstream []*Server
}

// Proxy reports whether this is a proxy (no worlds, no TPS).
func (s *Server) Proxy() bool { return s.Loader == "velocity" }

// DemoNetwork is the demo's network: a Velocity proxy in front of a lobby
// and a survival server, seven players online. Every name is invented.
func DemoNetwork() []*Server {
	lobby := &Server{
		Label: "Lobby", Name: "lobby", Loader: "paper", McVersion: "1.21.4",
		Max: 60, HeapMaxMB: 4096, HeapMB: 1240, TPS: 20.0, MSPT: 3.8,
		World: "lobby", Seed: 1337424242,
		Players: []string{"Juniper_Vale", "pixelfuchs"},
	}
	survival := &Server{
		Label: "Survival", Name: "survival", Loader: "paper", McVersion: "1.21.4",
		Max: 40, HeapMaxMB: 10240, HeapMB: 5630, TPS: 19.9, MSPT: 17.6,
		World: "world", Seed: -4172908836512230917,
		Players: []string{"mossyCobble", "Kestrel_42", "NightOwlMira", "Tobi_Baut", "lumen_ore"},
	}
	proxy := &Server{
		Label: "Proxy", Name: "proxy", Loader: "velocity", McVersion: "3.4.0",
		Max: 100, HeapMaxMB: 1024, HeapMB: 386,
		Downstream: []*Server{lobby, survival},
	}
	for _, s := range proxy.Downstream {
		proxy.Players = append(proxy.Players, s.Players...)
	}
	return []*Server{proxy, lobby, survival}
}

// OfflineUUID is the offline-mode player UUID (a v3 UUID over
// "OfflinePlayer:<name>"), as an offline server would assign it.
func OfflineUUID(name string) string {
	h := md5.Sum([]byte("OfflinePlayer:" + name))
	h[6] = h[6]&0x0f | 0x30
	h[8] = h[8]&0x3f | 0x80
	return uuid.UUID(h).String()
}

// Companion is one simulated plugin connection.
type Companion struct {
	Server *Server
	Logger *slog.Logger

	start time.Time

	mu     sync.Mutex
	token  string
	paired chan struct{}
	once   sync.Once
}

// NewCompanion returns a companion for one server, not yet paired.
func NewCompanion(s *Server, logger *slog.Logger) *Companion {
	if logger == nil {
		logger = slog.Default()
	}
	return &Companion{Server: s, Logger: logger, start: time.Now(), paired: make(chan struct{})}
}

// Paired is closed once the companion holds a token.
func (c *Companion) Paired() <-chan struct{} { return c.paired }

// Token is the agent token HomeHub issued, "" before pairing.
func (c *Companion) Token() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

// errAuth is a refusal from HomeHub: retrying the same credential is useless.
var errAuth = errors.New("refused")

// Run connects to wsURL (ws://host:port/api/mc/agent) and keeps the
// companion connected until ctx ends, reconnecting with backoff like the
// plugin does. Before it holds a token it pairs with a code from newCode,
// which is asked again only after HomeHub refused the previous one.
func (c *Companion) Run(ctx context.Context, wsURL string, newCode func(context.Context) (string, error)) {
	backoff := time.Second
	code := ""
	for ctx.Err() == nil {
		if c.Token() == "" && code == "" {
			var err error
			if code, err = newCode(ctx); err != nil {
				c.Logger.Warn("mcsim: no pairing code", "server", c.Server.Name, "error", err)
				code = ""
			}
		}
		var err error
		began := time.Now()
		if c.Token() != "" || code != "" {
			err = c.session(ctx, wsURL, code)
		}
		if time.Since(began) > 30*time.Second {
			backoff = time.Second // it was up for a while: reconnect promptly
		}
		if errors.Is(err, errAuth) {
			code = "" // a refused code is spent; a refused token is re-paired
			c.mu.Lock()
			c.token = ""
			c.mu.Unlock()
		}
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}

func (c *Companion) session(ctx context.Context, wsURL, code string) error {
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dctx, wsURL, nil)
	cancel()
	if err != nil {
		return err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(4 << 20)
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	var writeMu sync.Mutex
	send := func(f minecraft.Frame) error {
		raw, _ := json.Marshal(f)
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, raw)
	}
	read := func(timeout time.Duration) (*minecraft.Frame, error) {
		rctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		_, raw, err := conn.Read(rctx)
		if err != nil {
			return nil, err
		}
		return minecraft.Decode(raw)
	}

	s := c.Server
	first := minecraft.Frame{ServerName: s.Name, Loader: s.Loader, McVersion: s.McVersion, Companion: CompanionVersion}
	if tok := c.Token(); tok != "" {
		first.Type, first.Token = minecraft.FrameHello, tok
	} else {
		first.Type, first.Code = minecraft.FramePair, code
	}
	if err := send(first); err != nil {
		return err
	}
	reply, err := read(15 * time.Second)
	if err != nil {
		return err
	}
	switch reply.Type {
	case minecraft.FramePaired:
		c.mu.Lock()
		c.token = reply.Token
		c.mu.Unlock()
		c.once.Do(func() { close(c.paired) })
		c.Logger.Info("mcsim: companion paired", "server", s.Name)
	case minecraft.FrameWelcome:
	case minecraft.FrameErr:
		c.Logger.Warn("mcsim: companion refused", "server", s.Name, "reason", reply.Message)
		return errAuth
	default:
		return fmt.Errorf("unexpected %q frame", reply.Type)
	}

	// Authenticated: scrollback, players, a first status, then live.
	if err := send(minecraft.Frame{Type: minecraft.FrameBackfill, Lines: c.backfill(time.Now())}); err != nil {
		return err
	}
	if err := send(minecraft.Frame{Type: minecraft.FramePlayers, Players: c.players(time.Now())}); err != nil {
		return err
	}
	if err := send(minecraft.Frame{Type: minecraft.FrameStatus, Status: c.status(time.Now())}); err != nil {
		return err
	}

	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		n := 0
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				n++
				err := send(minecraft.Frame{Type: minecraft.FrameStatus, Status: c.status(now)})
				if err == nil && n%4 == 0 {
					err = send(minecraft.Frame{Type: minecraft.FramePlayers, Players: c.players(now)})
				}
				if line, ok := c.liveLine(now, n); ok && err == nil {
					err = send(minecraft.Frame{Type: minecraft.FrameConsole, Lines: []minecraft.ConsoleLine{line}})
				}
				if err != nil {
					stop()
					return
				}
			}
		}
	}()

	for {
		f, err := read(2 * time.Minute)
		if err != nil {
			return err
		}
		switch f.Type {
		case minecraft.FramePing:
			err = send(minecraft.Frame{Type: minecraft.FramePong})
		case minecraft.FrameCmd:
			ok, msg := c.command(f.Command)
			err = send(minecraft.Frame{Type: minecraft.FrameCmdResult, ID: f.ID, OK: ok, Message: msg})
			if err == nil {
				err = send(minecraft.Frame{Type: minecraft.FrameConsole, Lines: []minecraft.ConsoleLine{
					{TS: time.Now().UnixMilli(), Level: "INFO", Text: msg},
				}})
			}
		case minecraft.FramePlayerDetail:
			reply := minecraft.Frame{Type: minecraft.FramePlayerDetailResult, ID: f.ID}
			if d := c.detail(f.UUID); d != nil {
				reply.OK, reply.Detail = true, d
			} else {
				reply.Message = "player is not online"
			}
			err = send(reply)
		}
		if err != nil {
			return err
		}
	}
}

// ---- content ----------------------------------------------------------------

// hash01 is a stable pseudo-random value in [0,1) for a string.
func hash01(s string, salt int) float64 {
	h := md5.Sum([]byte(fmt.Sprintf("%s#%d", s, salt)))
	return float64(uint32(h[0])<<24|uint32(h[1])<<16|uint32(h[2])<<8|uint32(h[3])) / (1 << 32)
}

func wave(sec, period, phase float64) float64 {
	return math.Sin(2*math.Pi*sec/period + phase)
}

func r1(v float64) float64 { return math.Round(v*10) / 10 }
func r2(v float64) float64 { return math.Round(v*100) / 100 }

func (c *Companion) status(t time.Time) *minecraft.StatusSnapshot {
	s := c.Server
	sec := t.Sub(c.start).Seconds()
	st := &minecraft.StatusSnapshot{
		PlayersOnline: len(s.Players),
		PlayersMax:    s.Max,
		// A sawtooth: the heap fills, the collector empties it.
		HeapUsedMB: math.Round(s.HeapMB * (0.85 + 0.3*math.Mod(sec/240+hash01(s.Name, 1), 1))),
		HeapMaxMB:  s.HeapMaxMB,
	}
	if s.Proxy() {
		for _, d := range s.Downstream {
			st.Downstream = append(st.Downstream, minecraft.DownstreamServer{Name: d.Name, Players: len(d.Players)})
		}
		return st
	}
	st.MSPT = r1(s.MSPT * (1 + 0.12*wave(sec, 47, 0) + 0.05*wave(sec, 11, 1)))
	tps := s.TPS + 0.04*wave(sec, 63, 2)
	if st.MSPT < 50 {
		tps = math.Min(20, tps)
	}
	st.TPS = r2(tps)
	return st
}

var dimensions = []string{"", "_nether", "_the_end"}

func (c *Companion) players(t time.Time) []minecraft.Player {
	s := c.Server
	sec := t.Sub(c.start).Seconds()
	out := make([]minecraft.Player, 0, len(s.Players))
	for i, name := range s.Players {
		p := minecraft.Player{Name: name, UUID: OfflineUUID(name)}
		ping := 18 + int(70*hash01(name, 2)) + int(4*wave(sec, 13, float64(i)))
		p.PingMs = &ping
		if !s.Proxy() {
			dim := ""
			if s.World == "world" && hash01(name, 3) > 0.8 {
				dim = dimensions[1]
			}
			p.World = s.World + dim
			p.GameMode = "survival"
			if s.World == "lobby" {
				p.GameMode = "adventure"
			}
			x := r2(-800 + 1600*hash01(name, 4) + 12*wave(sec, 90, float64(i)))
			y := r2(64 + 40*hash01(name, 5))
			z := r2(-800 + 1600*hash01(name, 6) + 12*wave(sec, 110, float64(i)))
			health := r1(math.Min(20, 12+9*hash01(name, 7)))
			maxHealth := 20.0
			food := 14 + int(7*hash01(name, 8))
			level := 3 + int(38*hash01(name, 9))
			held := int(9 * hash01(name, 10))
			p.X, p.Y, p.Z = &x, &y, &z
			p.Health, p.MaxHealth, p.Food, p.Level, p.HeldSlot = &health, &maxHealth, &food, &level, &held
		}
		out = append(out, p)
	}
	return out
}

// backfill is the server's latest.log since it started, ending with the
// players' joins.
func (c *Companion) backfill(now time.Time) []minecraft.ConsoleLine {
	s := c.Server
	at := now.Add(-3*time.Hour - time.Duration(hash01(s.Name, 11)*3600)*time.Second)
	var out []minecraft.ConsoleLine
	add := func(step time.Duration, level, text string) {
		at = at.Add(step)
		out = append(out, minecraft.ConsoleLine{TS: at.UnixMilli(), Level: level, Text: text})
	}
	ms := time.Millisecond
	if s.Proxy() {
		add(0, "INFO", "Booting up Velocity "+s.McVersion+"...")
		add(120*ms, "INFO", "Loading localizations...")
		add(310*ms, "INFO", "Connections will use epoll channels, libdeflate (Linux x86_64) compression, OpenSSL 3.x (Linux x86_64) ciphers")
		add(40*ms, "INFO", "Loading plugins...")
		add(220*ms, "INFO", "Loaded plugin homehub-companion "+CompanionVersion+" by HomeHub")
		add(30*ms, "INFO", "Loaded plugin luckperms 5.4.141 by Luck")
		for _, d := range s.Downstream {
			add(5*ms, "INFO", fmt.Sprintf("Registered server %s (%s:25566)", d.Name, d.Name))
		}
		add(90*ms, "INFO", "Listening on /0.0.0.0:25565")
		add(10*ms, "INFO", "Done (1.42s)!")
		for i, d := range s.Downstream {
			for j, name := range d.Players {
				add(time.Duration(4+i*7+j*3)*time.Minute, "INFO", fmt.Sprintf("[connected player] %s (/10.20.0.%d:%d) has connected", name, 40+i*10+j, 50112+j*31))
				add(120*ms, "INFO", fmt.Sprintf("[server connection] %s -> %s has connected", name, d.Name))
			}
		}
		add(12*time.Minute, "INFO", "[HomeHub] connected to HomeHub")
		return out
	}
	add(0, "INFO", "Environment: Environment[sessionHost=https://sessionserver.mojang.com, servicesHost=https://api.minecraftservices.com, name=PROD]")
	add(900*ms, "INFO", "Loaded 1370 recipes")
	add(400*ms, "INFO", "Starting minecraft server version "+s.McVersion)
	add(2*ms, "INFO", "Loading properties")
	add(3*ms, "INFO", "This server is running Paper version 1.21.4-232-ver/1.21.4@12e9a4f (MC: "+s.McVersion+")")
	add(30*ms, "INFO", "Server Ping Player Sample Count: 12")
	add(5*ms, "INFO", "Using 4 threads for Netty based IO")
	add(180*ms, "INFO", "Default game type: SURVIVAL")
	add(2*ms, "INFO", "Generating keypair")
	add(15*ms, "INFO", "Starting Minecraft server on *:25566")
	add(400*ms, "INFO", "[HomeHub] Loading server plugin homehub-companion v"+CompanionVersion)
	add(60*ms, "INFO", "Server permissions file permissions.yml is empty, ignoring it")
	add(300*ms, "INFO", fmt.Sprintf("Preparing level \"%s\"", s.World))
	add(1200*ms, "INFO", "Preparing start region for dimension minecraft:overworld")
	add(900*ms, "INFO", "Preparing spawn area: 52%")
	add(600*ms, "INFO", "Time elapsed: 1874 ms")
	if s.World == "world" {
		add(10*ms, "INFO", "Preparing start region for dimension minecraft:the_nether")
		add(700*ms, "INFO", "Time elapsed: 703 ms")
		add(10*ms, "INFO", "Preparing start region for dimension minecraft:the_end")
		add(400*ms, "INFO", "Time elapsed: 392 ms")
	}
	add(50*ms, "INFO", "[HomeHub] Enabling homehub-companion v"+CompanionVersion)
	add(30*ms, "INFO", fmt.Sprintf("World %s: seed %d, world border 10000 blocks, difficulty normal, view distance 10", s.World, s.Seed))
	add(20*ms, "INFO", "Running delayed init tasks")
	add(80*ms, "INFO", "Done (6.214s)! For help, type \"help\"")
	add(5*ms, "INFO", "Timings Reset")
	for j, name := range s.Players {
		add(time.Duration(4+j*5)*time.Minute, "INFO", fmt.Sprintf("%s[/10.20.0.1:%d] logged in with entity id %d at ([%s]%.1f, %.1f, %.1f)",
			name, 41000+j*97, 180+j*23, s.World, -120+hash01(name, 12)*240, 64.0, -120+hash01(name, 13)*240))
		add(10*ms, "INFO", name+" joined the game")
	}
	if s.World == "world" {
		add(9*time.Minute, "INFO", "<NightOwlMira> anyone up for the end raid later?")
		add(40*time.Second, "INFO", "<Kestrel_42> after I finish the iron farm, sure")
		add(3*time.Minute, "INFO", "mossyCobble has made the advancement [Hot Tourist Destinations]")
		add(11*time.Minute, "WARN", "Can't keep up! Is the server overloaded? Running 2143ms or 42 ticks behind")
		add(4*time.Minute, "INFO", "Tobi_Baut has made the advancement [Diamonds!]")
	}
	add(5*time.Minute, "INFO", "Saving the game (this may take a moment!)")
	add(800*ms, "INFO", "Saved the game")
	return out
}

var survivalChat = []string{
	"<lumen_ore> who left the nether portal unlit again",
	"<Tobi_Baut> trading 3 mending books, dm me",
	"<mossyCobble> base tour at 8?",
	"<Kestrel_42> iron farm is up, 400/h",
	"<NightOwlMira> brb",
	"Kestrel_42 has made the advancement [Sniper Duel]",
}

// liveLine is the occasional live console line (every ~30 s per server).
func (c *Companion) liveLine(t time.Time, n int) (minecraft.ConsoleLine, bool) {
	s := c.Server
	if n%6 != int(hash01(s.Name, 14)*6) {
		return minecraft.ConsoleLine{}, false
	}
	line := minecraft.ConsoleLine{TS: t.UnixMilli(), Level: "INFO"}
	switch {
	case s.Proxy():
		line.Text = fmt.Sprintf("[server connection] %s -> lobby has connected", s.Players[(n/6)%len(s.Players)])
	case s.World == "world":
		line.Text = survivalChat[(n/6)%len(survivalChat)]
	default:
		if (n/6)%2 == 0 {
			line.Text = "Saving the game (this may take a moment!)"
		} else {
			line.Text = "Saved the game"
		}
	}
	return line, true
}

func (c *Companion) command(cmd string) (bool, string) {
	s := c.Server
	cmd = strings.TrimPrefix(strings.TrimSpace(cmd), "/")
	switch strings.ToLower(strings.Fields(cmd + " x")[0]) {
	case "list", "glist":
		return true, fmt.Sprintf("There are %d of a max of %d players online: %s", len(s.Players), s.Max, strings.Join(s.Players, ", "))
	case "tps":
		return true, fmt.Sprintf("TPS from last 1m, 5m, 15m: %.1f, %.1f, %.1f", s.TPS, s.TPS, 20.0)
	case "save-all":
		return true, "Saved the game"
	}
	return true, "Executed: " + cmd
}

// detail is the player-detail document the Paper companion builds.
func (c *Companion) detail(id string) json.RawMessage {
	s := c.Server
	if s.Proxy() {
		return nil
	}
	for _, p := range c.players(time.Now()) {
		if p.UUID != id && !strings.EqualFold(p.Name, id) {
			continue
		}
		name := p.Name
		item := func(slot int, typ string, count int, ench map[string]int) map[string]any {
			m := map[string]any{"slot": slot, "type": typ, "count": count}
			if ench != nil {
				m["enchants"] = ench
			}
			return m
		}
		armorPiece := func(typ string, ench map[string]int) map[string]any {
			m := item(0, typ, 1, ench)
			delete(m, "slot")
			return m
		}
		doc := map[string]any{
			"name": name, "uuid": p.UUID, "gameMode": p.GameMode, "op": name == "mossyCobble",
			"position": map[string]any{"world": p.World, "x": *p.X, "y": *p.Y, "z": *p.Z, "yaw": r1(360*hash01(name, 20) - 180), "pitch": r1(30*hash01(name, 21) - 15)},
			"vitals": map[string]any{"health": *p.Health, "maxHealth": *p.MaxHealth, "food": *p.Food, "saturation": 4.2,
				"level": *p.Level, "exp": r2(hash01(name, 22)), "totalExperience": 7 * *p.Level * *p.Level / 2,
				"remainingAir": 300, "maximumAir": 300, "pingMs": *p.PingMs},
			"inventory": map[string]any{
				"heldSlot": *p.HeldSlot,
				"items": []any{
					item(0, "diamond_sword", 1, map[string]int{"sharpness": 5, "unbreaking": 3, "mending": 1}),
					item(1, "diamond_pickaxe", 1, map[string]int{"efficiency": 5, "fortune": 3}),
					item(2, "bow", 1, map[string]int{"power": 4, "infinity": 1}),
					item(3, "cooked_beef", 37, nil),
					item(4, "torch", 64, nil),
					item(5, "oak_log", 48, nil),
					item(8, "water_bucket", 1, nil),
					item(9, "arrow", 1, nil),
					item(12, "iron_ingot", 23, nil),
					item(13, "redstone", 41, nil),
					item(18, "cobblestone", 64, nil),
					item(19, "cobblestone", 64, nil),
				},
				"armor": map[string]any{
					"helmet":     armorPiece("iron_helmet", nil),
					"chestplate": armorPiece("diamond_chestplate", map[string]int{"protection": 4}),
					"leggings":   armorPiece("iron_leggings", nil),
					"boots":      armorPiece("diamond_boots", map[string]int{"feather_falling": 4}),
				},
				"offHand": armorPiece("shield", nil),
			},
			"enderChest": []any{item(0, "shulker_box", 1, nil), item(1, "ender_pearl", 16, nil)},
			"statistics": map[string]any{
				"playtimeHours": r1(20 + 180*hash01(name, 23)), "deaths": 3 + int(30*hash01(name, 24)),
				"mobKills": 200 + int(1800*hash01(name, 25)), "playerKills": 0, "jumps": 9000 + int(40000*hash01(name, 26)),
				"damageDealt": r1(4000 * hash01(name, 27)), "damageTaken": r1(2500 * hash01(name, 28)),
				"walkedBlocks": r1(90000 * hash01(name, 29)), "sprintedBlocks": r1(40000 * hash01(name, 30)), "flownBlocks": r1(12000 * hash01(name, 31)),
			},
			"firstPlayed": c.start.Add(-time.Duration(30+200*hash01(name, 32)) * 24 * time.Hour).UnixMilli(),
			"lastPlayed":  c.start.UnixMilli(),
		}
		raw, _ := json.Marshal(doc)
		return raw
	}
	return nil
}
