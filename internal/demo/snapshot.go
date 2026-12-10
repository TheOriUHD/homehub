package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// A snapshot is every read the demo answers, saved as JSON files with an
// index, for apps that ship the demo built in instead of calling a server.

// Entry is one saved reply.
type Entry struct {
	Template string `json:"template"` // the spec path, e.g. /proxmox/{id}/guests
	Path     string `json:"path"`     // the concrete path under /api
	Status   int    `json:"status"`
	File     string `json:"file"`
}

// Index lists the saved replies.
type Index struct {
	Version     string    `json:"version"`
	GeneratedAt time.Time `json:"generatedAt"`
	Entries     []Entry   `json:"entries"`
}

var reParam = regexp.MustCompile(`\{(\w+)\}`)

// Snapshot signs in to the demo at base (http://host:port) and saves the
// JSON reply of every GET operation in spec into out. Path parameters are
// filled from earlier replies: the list one level up, by the parameter's
// own name, then "id", then "name"; a leading {id} tries every integration.
func Snapshot(ctx context.Context, base string, spec *openapi3.T, version, out string) (*Index, error) {
	c := &http.Client{Timeout: 30 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/auth/demo", strings.NewReader(`{"name":"Snapshot"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	var tok struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if tok.Token == "" {
		return nil, fmt.Errorf("demo sign-in failed: HTTP %d", resp.StatusCode)
	}
	get := func(p string) (int, []byte, string) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api"+p, nil)
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		resp, err := c.Do(req)
		if err != nil {
			return 0, nil, ""
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		return resp.StatusCode, b, resp.Header.Get("Content-Type")
	}

	var templates []string
	for p, item := range spec.Paths.Map() {
		if item.Get == nil || !jsonReply(item.Get) {
			continue
		}
		templates = append(templates, p)
	}
	// Fewer parameters first, so the lists a deeper path needs are saved.
	sort.Slice(templates, func(i, j int) bool {
		ni, nj := strings.Count(templates[i], "{"), strings.Count(templates[j], "{")
		if ni != nj {
			return ni < nj
		}
		return templates[i] < templates[j]
	})

	saved := map[string]any{} // concrete path -> decoded reply
	var integrationIDs []string
	if st, b, _ := get("/integrations"); st == http.StatusOK {
		var list []map[string]any
		_ = json.Unmarshal(b, &list)
		for _, it := range list {
			if id, ok := it["id"].(string); ok {
				integrationIDs = append(integrationIDs, id)
			}
		}
	}

	if err := os.MkdirAll(filepath.Join(out, "replies"), 0o755); err != nil {
		return nil, err
	}
	idx := &Index{Version: version, GeneratedAt: time.Now().UTC()}
	for _, tpl := range templates {
		for _, concrete := range expand(tpl, saved, integrationIDs) {
			st, body, ct := get(concrete)
			if st != http.StatusOK || !strings.Contains(ct, "json") {
				continue
			}
			var v any
			if json.Unmarshal(body, &v) != nil {
				continue
			}
			saved[concrete] = v
			name := fileName(concrete)
			var pretty bytes.Buffer
			_ = json.Indent(&pretty, body, "", "  ")
			if err := os.WriteFile(filepath.Join(out, "replies", name), pretty.Bytes(), 0o644); err != nil {
				return nil, err
			}
			idx.Entries = append(idx.Entries, Entry{Template: tpl, Path: concrete, Status: st, File: "replies/" + name})
		}
	}
	b, _ := json.MarshalIndent(idx, "", "  ")
	if err := os.WriteFile(filepath.Join(out, "index.json"), b, 0o644); err != nil {
		return nil, err
	}
	if len(idx.Entries) == 0 {
		return idx, errors.New("no replies saved")
	}
	return idx, nil
}

func jsonReply(op *openapi3.Operation) bool {
	if op.Responses == nil {
		return false
	}
	r := op.Responses.Status(200)
	if r == nil || r.Value == nil {
		return false
	}
	for ct := range r.Value.Content {
		if strings.Contains(ct, "json") {
			return true
		}
	}
	return false
}

const maxPerParam = 3

// expand fills a template's parameters left to right.
func expand(tpl string, saved map[string]any, integrationIDs []string) []string {
	partial := []string{tpl}
	for {
		var next []string
		done := true
		for _, p := range partial {
			loc := reParam.FindStringSubmatchIndex(p)
			if loc == nil {
				next = append(next, p)
				continue
			}
			done = false
			param := p[loc[2]:loc[3]]
			prefix := strings.TrimRight(p[:loc[0]], "/")
			var values []string
			if param == "id" && !strings.Contains(prefix, "{") && prefix != "" {
				// A leading {id} is an integration (or a list's own item):
				// every integration, plus the list one level up if any.
				values = append(append(values, integrationIDs...), harvest(saved[prefix], param)...)
				values = unique(values)
			} else {
				values = harvest(saved[prefix], param)
				if len(values) == 0 {
					// No list at the exact prefix: try the replies beside it
					// (/amp/1/overview lists the instances of /amp/1/instances/{instanceId}).
					parent := prefix[:max(strings.LastIndex(prefix, "/"), 0)]
					keys := make([]string, 0, len(saved))
					for k := range saved {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						if parent != "" && strings.HasPrefix(k, parent+"/") {
							values = unique(append(values, harvest(saved[k], param)...))
						}
					}
					if len(values) > maxPerParam {
						values = values[:maxPerParam]
					}
				}
			}
			for _, v := range values {
				next = append(next, p[:loc[0]]+url.PathEscape(v)+p[loc[1]:])
			}
		}
		partial = next
		if done || len(partial) == 0 {
			return partial
		}
	}
}

// harvest takes values for param from the objects of a saved reply.
func harvest(v any, param string) []string {
	if v == nil {
		return nil
	}
	for _, key := range []string{param, "id", "name"} {
		seen := map[string]bool{}
		var out []string
		walk(v, func(obj map[string]any) {
			if len(out) >= maxPerParam {
				return
			}
			switch x := obj[key].(type) {
			case string:
				if x != "" && !seen[x] {
					seen[x] = true
					out = append(out, x)
				}
			case float64:
				s := fmt.Sprintf("%.0f", x)
				if !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			}
		})
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// walk visits the objects inside arrays (the items of lists), not the reply
// object itself, so a field of the parent is not taken for an item's.
func walk(v any, fn func(map[string]any)) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				fn(m)
			}
			walk(e, fn)
		}
	case map[string]any:
		for _, e := range x {
			walk(e, fn)
		}
	}
}

var reUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func fileName(p string) string {
	s := reUnsafe.ReplaceAllString(strings.Trim(p, "/"), "_")
	if len(s) > 180 {
		s = s[:180]
	}
	return s + ".json"
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
