package upstream

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The monitoring types are read-only by contract. Their fixture servers fail on
// any write they see; this catches the call no test happens to reach.
func TestDriversHoldNoWriteCall(t *testing.T) {
	http := regexp.MustCompile(`http\.Method(Post|Put|Patch|Delete)|http\.NewRequest|http\.Post|\.Do\(`)
	sql := regexp.MustCompile(`(?i)\b(insert\s+into|update\s+\w+\s+set|delete\s+from|drop\s+(table|database|schema|role)|truncate\s+|alter\s+(table|role|system)|create\s+table|grant\s+\w+\s+on)`)
	for _, pkg := range []string{"pbs", "postgresql", "unraid", "forgejo", "prometheus", "grafana", "uptimekuma", "ntfy", "pocketid", "cloudflared"} {
		files, err := filepath.Glob(filepath.Join("..", pkg, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v", pkg, err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			if m := http.FindString(text); m != "" {
				t.Errorf("%s calls %s", file, m)
			}
			if m := sql.FindString(text); m != "" {
				t.Errorf("%s holds %q", file, m)
			}
			if strings.Contains(text, "QueryJSON") != (pkg == "unraid") {
				t.Errorf("%s: only unraid may post, and only queries", file)
			}
			if strings.Contains(text, "mutation") {
				t.Errorf("%s mentions a mutation", file)
			}
		}
	}
}

// The switch speaks JSON-RPC over POST, so it cannot pass the scan above. Its
// rule instead: POST only to the sign-in, /ubus and the MCP endpoint; only
// the read methods of the switch's hand-off (DESIGN.md §4.0), only the few
// writes HomeHub offers (§4.5.2, §4.5.3), and none of the calls §5.11 rules
// out, not even by name.
func TestSwitchDriverCallsOnlyWhatItMay(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "switchui", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("switchui: %v", err)
	}
	sql := regexp.MustCompile(`(?i)\b(insert\s+into|update\s+\w+\s+set|delete\s+from|drop\s+(table|database|schema|role)|truncate\s+|alter\s+(table|role|system)|create\s+table)`)
	verbs := regexp.MustCompile(`http\.Method(Put|Patch|Delete)|http\.Post\b|http\.NewRequest\(`)
	posts := regexp.MustCompile(`http\.MethodPost, c\.base\+(\w+)`)
	forbidden := []string{
		`"unifi_clients"`, `"vendor_download"`, `"vendor_status"`, `"tls_status"`, `"git_`, `"sso_`, `"apikey_`,
		`"wol_buttons`, `"job_start"`, `"restore_backup"`, `"firmware_`, `"ssh_keys`, `"mqtt_`, `"unifi_`, `"tls_save"`,
		`"profile_`, `"assign"`, `"history_restore`, `"counters"`, `"fdb"`, `"arp"`, `"mdb"`,
		`cgi-backup`, `cgi-io`, `cgi-exec`, `cgi-upload`, `cgi-download`, `"uci"`, `"session"`,
		`"system"`, `"rpc-sys"`, `"luci"`, `"network.interface"`, `"reboot"`, `"factory"`, `"password_set"`, `"upgrade_`,
	}
	allowed := map[string]map[string]bool{
		"readMethods": {
			"switchui.status": true, "switchui.ports": true, "switchui.vlans": true, "switchui.lldp": true, "switchui.optics": true,
			"switchui-stats.history": true, "switchui-stats.events": true, "switchui-stats.log": true, "switchui-stats.devices": true,
			"switchui.ctl.stp_status": true, "switchui.ctl.fan_status": true, "switchui.ctl.health": true,
			"switchui.ctl.history_list": true, "switchui.ctl.vendor_lookup": true,
			"switchui.ctl.state": true, "switchui.ctl.runtime_state": true,
		},
		"writeMethods": {
			"switchui.ctl.alias": true, "switchui.ctl.locate": true, "switchui.ctl.fan_save": true, "switchui.ctl.wake": true,
			"switchui.ctl.port_runtime_set": true, "switchui.ctl.pin": true, "switchui.ctl.unpin": true,
			"switchui.ctl.block": true, "switchui.ctl.unblock": true, "switchui.ctl.runtime_confirm": true,
			"switchui.ctl.runtime_discard": true, "switchui.ctl.history_note": true,
		},
		"mcpTools": {"set_port_enabled": true, "set_port_vlans": true, "set_port_description": true, "confirm_change": true},
	}
	listed := regexp.MustCompile(`(?m)^\s*"([a-z.\-_]+)":\s*true,`)
	seen := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if m := sql.FindString(text); m != "" {
			t.Errorf("%s holds %q", file, m)
		}
		if m := verbs.FindString(text); m != "" {
			t.Errorf("%s calls %s", file, m)
		}
		for _, m := range posts.FindAllStringSubmatch(text, -1) {
			if m[1] != "authPath" && m[1] != "ubusPath" && m[1] != "mcpPath" {
				t.Errorf("%s posts to %s", file, m[1])
			}
		}
		if n := strings.Count(text, "http.MethodPost"); n != len(posts.FindAllString(text, -1)) {
			t.Errorf("%s has a POST that is not to the sign-in, /ubus or MCP", file)
		}
		for _, f := range forbidden {
			if strings.Contains(text, f) {
				t.Errorf("%s mentions %s", file, f)
			}
		}
		for list, ok := range allowed {
			i := strings.Index(text, "var "+list+" = map[string]bool{")
			if i < 0 {
				continue
			}
			seen[list] = true
			block := text[i : i+strings.Index(text[i:], "\n}")]
			for _, m := range listed.FindAllStringSubmatch(block, -1) {
				if !ok[m[1]] {
					t.Errorf("%s holds %s, which the switch's hand-off does not allow", list, m[1])
				}
			}
		}
	}
	for list := range allowed {
		if !seen[list] {
			t.Errorf("the switch driver's %s list is gone", list)
		}
	}
}
