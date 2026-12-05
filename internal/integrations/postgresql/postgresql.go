// Package postgresql reads a PostgreSQL server's databases, activity and table
// sizes. There is no row browser and no query box, unlike the MySQL module, and
// every session it opens is read-only at the server.
package postgresql

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const (
	TypeID      = "postgresql"
	readingsTTL = 20 * time.Second
	// fullPct is where connections start to count as a problem.
	fullPct   = 85
	maxTables = 500
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "PostgreSQL" }
func (Driver) Description() string {
	return "Databases with size and connections, tables with size and row estimate, and activity by state. Read-only, with no query box."
}
func (Driver) SecretNames() []string { return []string{"username", "password"} }

// tlsModes are libpq's sslmode values, which pgx reads as they are.
var tlsModes = map[string]bool{"disable": true, "prefer": true, "require": true, "verify-ca": true, "verify-full": true}

type target struct {
	host, port, tlsMode, database, user, pass string
}

func newTarget(config map[string]any, secrets map[string]string) (*target, error) {
	host := upstream.Str(config, "host")
	if host == "" {
		return nil, errors.New("host is required, e.g. db.lan or 192.168.1.22")
	}
	port := upstream.Str(config, "port")
	if port == "" {
		port = "5432"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("port %q is not a valid port", port)
	}
	mode := upstream.Str(config, "tlsMode")
	if mode == "" {
		mode = "prefer"
	}
	if !tlsModes[mode] {
		return nil, fmt.Errorf("TLS mode %q is not one of disable, prefer, require, verify-ca, verify-full", mode)
	}
	database := upstream.Str(config, "database")
	if database == "" {
		database = "postgres"
	}
	if secrets["username"] == "" {
		return nil, errors.New("a username is required — a role with pg_monitor is enough")
	}
	return &target{host: host, port: port, tlsMode: mode, database: database, user: secrets["username"], pass: secrets["password"]}, nil
}

// connect opens one session to a database. The session is read-only at the
// server, so a mistake here cannot become a write there.
func (t *target) connect(ctx context.Context, database string) (*pgx.Conn, error) {
	u := url.URL{
		Scheme: "postgres", User: url.UserPassword(t.user, t.pass),
		Host: net.JoinHostPort(t.host, t.port), Path: "/" + database,
		RawQuery: url.Values{"sslmode": {t.tlsMode}, "application_name": {"homehub"}}.Encode(),
	}
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, errors.New("the connection settings are not valid")
	}
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.ConnectTimeout = integration.UpstreamCallTime
	return pgx.ConnectConfig(ctx, cfg)
}

func friendly(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "28P01", "28000":
			return "password authentication failed — check the username and password"
		case "3D000":
			return "that database does not exist — check the default database"
		case "42501":
			return "the role lacks a privilege — grant it pg_monitor"
		}
		return pg.Message
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "server refused TLS") || strings.Contains(msg, "SSL is not enabled"):
		return "the server does not offer TLS — set the TLS mode to disable or enable TLS on the server"
	case strings.Contains(msg, "no pg_hba.conf entry"):
		return "pg_hba.conf has no entry for this host — allow HomeHub's address on the server"
	case strings.Contains(msg, "password authentication failed"):
		return "password authentication failed — check the username and password"
	}
	return upstream.Friendly(err)
}

func (Driver) Test(ctx context.Context, config map[string]any, secrets map[string]string) integration.TestResult {
	t, err := newTarget(config, secrets)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	conn, err := t.connect(ctx, t.database)
	if err != nil {
		return integration.TestResult{OK: false, Message: friendly(err)}
	}
	defer conn.Close(context.Background())
	o, err := read(ctx, conn)
	if err != nil {
		return integration.TestResult{OK: false, Message: friendly(err)}
	}
	return integration.TestResult{
		OK:      true,
		Message: fmt.Sprintf("Connected to PostgreSQL %s, %d databases", shortVersion(o.Version), len(o.Databases)),
		Detail:  map[string]any{"version": o.Version},
	}
}

func (d Driver) Open(ctx context.Context, inst integration.Instance, deps integration.Deps) (integration.Connection, error) {
	secrets := map[string]string{}
	for _, name := range d.SecretNames() {
		if v, err := deps.Secret(ctx, name); err == nil {
			secrets[name] = v
		}
	}
	t, err := newTarget(inst.Config, secrets)
	if err != nil {
		return nil, err
	}
	return &Conn{target: t, inst: inst}, nil
}

// Overview is one reading of the server.
type Overview struct {
	Version        string     `json:"version"`
	MaxConnections int        `json:"maxConnections"`
	Connections    int        `json:"connections"`
	CacheHitRatio  *float64   `json:"cacheHitRatio,omitempty"`
	TotalBytes     int64      `json:"totalBytes"`
	Databases      []Database `json:"databases"`
	Activity       []Activity `json:"activity"`
}

// Database is one database. Size is absent without CONNECT on it.
type Database struct {
	Name        string `json:"name"`
	SizeBytes   *int64 `json:"sizeBytes,omitempty"`
	Connections int    `json:"connections"`
}

// Activity is a count of sessions in one state. A role without pg_read_all_stats
// sees other sessions with no state, so those land on "unknown".
type Activity struct {
	State string `json:"state"`
	Count int    `json:"count"`
}

// Table is one user table.
type Table struct {
	Schema    string `json:"schema"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
	Rows      int64  `json:"rows"`
}

func shortVersion(full string) string {
	fields := strings.Fields(full)
	if len(fields) >= 2 {
		return fields[1]
	}
	return full
}

func read(ctx context.Context, conn *pgx.Conn) (*Overview, error) {
	out := &Overview{Databases: []Database{}, Activity: []Activity{}}
	err := conn.QueryRow(ctx, `SELECT version(), current_setting('max_connections')::int`).Scan(&out.Version, &out.MaxConnections)
	if err != nil {
		return nil, err
	}
	// Size reads need CONNECT on the database, which a monitoring role may not
	// have everywhere; asking without the check would fail the whole list.
	rows, err := conn.Query(ctx, `
		SELECT d.datname,
		       CASE WHEN has_database_privilege(d.datname, 'CONNECT') THEN pg_database_size(d.datname) END,
		       (SELECT count(*) FROM pg_stat_activity a WHERE a.datname = d.datname)::int
		FROM pg_database d
		WHERE d.datallowconn AND NOT d.datistemplate
		ORDER BY d.datname`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var db Database
		if err := rows.Scan(&db.Name, &db.SizeBytes, &db.Connections); err != nil {
			rows.Close()
			return nil, err
		}
		if db.SizeBytes != nil {
			out.TotalBytes += *db.SizeBytes
		}
		out.Databases = append(out.Databases, db)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = conn.Query(ctx, `
		SELECT coalesce(state, 'unknown'), count(*)::int
		FROM pg_stat_activity
		WHERE backend_type = 'client backend'
		GROUP BY 1 ORDER BY 2 DESC, 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.State, &a.Count); err != nil {
			rows.Close()
			return nil, err
		}
		out.Connections += a.Count
		out.Activity = append(out.Activity, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	err = conn.QueryRow(ctx, `
		SELECT sum(blks_hit)::float8 / nullif(sum(blks_hit) + sum(blks_read), 0)::float8
		FROM pg_stat_database`).Scan(&out.CacheHitRatio)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func problems(o *Overview) []string {
	if o.MaxConnections > 0 && float64(o.Connections)/float64(o.MaxConnections)*100 > fullPct {
		return []string{fmt.Sprintf("connections are above %d %% of max_connections", fullPct)}
	}
	return nil
}

// Conn implements integration.Connection. It keeps no session open: a reading
// every 20 seconds does not earn a connection slot on someone else's server.
type Conn struct {
	target *target
	inst   integration.Instance
	cache  upstream.Cache[*Overview]
}

func (c *Conn) Close() {}

// Overview returns the latest reading.
func (c *Conn) Overview(ctx context.Context) (*Overview, error) {
	return c.cache.Get(ctx, readingsTTL, func(ctx context.Context) (*Overview, error) {
		conn, err := c.target.connect(ctx, c.target.database)
		if err != nil {
			return nil, err
		}
		defer conn.Close(context.Background())
		return read(ctx, conn)
	})
}

// Tables lists one database's tables, largest first. The caller checks the name
// against the database list before it gets here.
func (c *Conn) Tables(ctx context.Context, database string) ([]Table, error) {
	ctx, cancel := context.WithTimeout(ctx, integration.UpstreamCallTime)
	defer cancel()
	conn, err := c.target.connect(ctx, database)
	if err != nil {
		return nil, errors.New(friendly(err))
	}
	defer conn.Close(context.Background())
	rows, err := conn.Query(ctx, `
		SELECT schemaname::text, relname::text, pg_total_relation_size(relid), n_live_tup
		FROM pg_stat_user_tables
		ORDER BY 3 DESC, 1, 2
		LIMIT $1`, maxTables)
	if err != nil {
		return nil, errors.New(friendly(err))
	}
	defer rows.Close()
	out := []Table{}
	for rows.Next() {
		var table Table
		if err := rows.Scan(&table.Schema, &table.Name, &table.SizeBytes, &table.Rows); err != nil {
			return nil, err
		}
		out = append(out, table)
	}
	return out, rows.Err()
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	o, err := c.Overview(ctx)
	if err != nil {
		return integration.Health{Status: integration.StatusUnreachable, Message: friendly(err)}
	}
	return upstream.Verdict(problems(o))
}

func (c *Conn) Resources(ctx context.Context) ([]integration.Resource, error) {
	root := c.inst.ResourcePath()
	out := []integration.Resource{{Path: root, Kind: "instance", Name: c.inst.Name}}
	o, err := c.Overview(ctx)
	if err != nil {
		return out, err
	}
	for _, db := range o.Databases {
		out = append(out, integration.Resource{Path: root + "/database/" + db.Name, Kind: "database", Name: db.Name})
	}
	return out, nil
}

func (c *Conn) Collect(ctx context.Context) ([]metrics.Sample, error) {
	o, err := c.Overview(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res := c.inst.ResourcePath()
	out := []metrics.Sample{
		{Resource: res, Metric: "databases", Unit: "count", TS: now, Value: float64(len(o.Databases))},
		{Resource: res, Metric: "connections", Unit: "count", TS: now, Value: float64(o.Connections)},
		{Resource: res, Metric: "size_bytes", Unit: "bytes", TS: now, Value: float64(o.TotalBytes)},
	}
	if o.CacheHitRatio != nil {
		out = append(out, metrics.Sample{Resource: res, Metric: "cache_hit_ratio", Unit: "fraction", TS: now, Value: *o.CacheHitRatio})
	}
	return out, nil
}
