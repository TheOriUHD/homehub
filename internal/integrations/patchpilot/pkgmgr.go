package patchpilot

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Package-manager matrix. Harvested from the patchpilot spec §8. Every
// command runs non-interactively so a missing NOPASSWD entry fails loudly
// instead of hanging on a password prompt. Paths is the resolved
// absolute-path map from detection (§7.3): the remote account is whitelisted
// by absolute path, so we invoke by absolute path too.

const (
	MgrApt        = "apt"
	MgrAptProxmox = "apt_proxmox"
	MgrDNF        = "dnf"
	MgrPacman     = "pacman"
	MgrZypper     = "zypper"
	MgrApk        = "apk"
)

// AllManagers is the detection preference order (first found wins).
var AllManagers = []string{MgrApt, MgrDNF, MgrPacman, MgrZypper, MgrApk}

// probeBinaries are the command-line names detection looks for, per manager.
func managerBinaries(mgr string) []string {
	switch mgr {
	case MgrApt, MgrAptProxmox:
		return []string{"apt-get", "apt", "dpkg"}
	case MgrDNF:
		return []string{"dnf", "needs-restarting"}
	case MgrPacman:
		return []string{"pacman"}
	case MgrZypper:
		return []string{"zypper"}
	case MgrApk:
		return []string{"apk"}
	}
	return nil
}

// sudoersBinaries are the package-manager binaries actually invoked via sudo,
// i.e. the only ones that belong in the NOPASSWD drop-in. Deliberately narrower
// than managerBinaries (which also lists detection-only names): apt and dpkg
// are never run with sudo, and granting them NOPASSWD would hand out a needless
// second direct arbitrary-root primitive (dpkg maintainer scripts) beyond the
// one apt-get already implies. Debian therefore lists apt-get alone.
func sudoersBinaries(mgr string) []string {
	switch mgr {
	case MgrApt, MgrAptProxmox:
		return []string{"apt-get"}
	case MgrDNF:
		return []string{"dnf"} // needs-restarting is added separately below
	case MgrPacman:
		return []string{"pacman"}
	case MgrZypper:
		return []string{"zypper"}
	case MgrApk:
		return []string{"apk"}
	}
	return nil
}

// RequiredCommands must all resolve to an absolute path or bootstrap aborts.
func RequiredCommands(mgr string) []string {
	base := append([]string{}, managerBinaries(mgr)...)
	base = append(base, "test", "systemctl", "reboot", "shutdown")
	return base
}

// ManagerDisplayName is a friendly label for the UI.
func ManagerDisplayName(mgr string) string {
	switch mgr {
	case MgrApt:
		return "APT"
	case MgrAptProxmox:
		return "APT (Proxmox)"
	case MgrDNF:
		return "DNF"
	case MgrPacman:
		return "pacman"
	case MgrZypper:
		return "zypper"
	case MgrApk:
		return "apk"
	}
	return mgr
}

// path returns the resolved absolute path for a binary, falling back to the
// bare name (so commands still form on a host whose resolution was partial).
func path(paths map[string]string, name string) string {
	if p := paths[name]; p != "" {
		return p
	}
	return name
}

// aptAcquire bounds apt's network fetches so one slow or blackholed mirror
// (the classic security.ubuntu.com-over-IPv6 stall) can't hang a run: cap each
// connection at 20s, retry a bounded 3 times, and prefer IPv4 to sidestep a
// dead AAAA route. Homelab hosts are effectively always IPv4-reachable; a
// genuinely IPv6-only host is the rare exception.
const aptAcquire = " -o Acquire::Retries=3 -o Acquire::http::Timeout=20 -o Acquire::https::Timeout=20 -o Acquire::ForceIPv4=true"

// aptLock makes apt wait for a lock another apt or dpkg holds instead of
// exiting 100 on the spot. The holder is usually unattended-upgrades, or the
// apt-get of a run that was aborted — aborting stops HomeHub waiting, it does
// not kill the remote command, because killing dpkg mid-configure is the one
// way to leave a host worse than it was. Ten minutes covers a large upgrade;
// apt older than 1.9.11 ignores the option and behaves as before.
const aptLock = " -o DPkg::Lock::Timeout=600"

// aptLockWait is a shell preamble defining pp_wait_apt, run before every apt
// step. DPkg::Lock::Timeout only covers dpkg's own lock; the cache lock on
// /var/lib/apt/lists that `apt-get update` takes first still fails on the
// spot (apt 2.6 answers "Could not get lock" and exits 100 at once), and that
// is the lock a still-running apt-get from an aborted run holds. apt offers
// no side-effect-free way to ask, so we read the kernel's own ledger:
// /proc/locks lists every POSIX lock by device and inode, is readable by
// anyone, and needs nothing beyond stat and grep, which every Debian and
// Ubuntu has. We wait while any of apt's or dpkg's lock files is write-locked,
// up to ten minutes, saying so once in the log, then let the real command
// report whatever is still wrong.
func aptLockWait() string {
	// stat's %D is the filesystem device (st_dev) in hex — %t/%T would be the
	// device-node numbers of a special file, which is not what the lock table
	// keys on. The major/minor split follows glibc's dev_t encoding.
	return `pp_apt_locked() { for f in /var/lib/apt/lists/lock /var/lib/dpkg/lock-frontend /var/lib/dpkg/lock; do [ -e "$f" ] || continue; set -- $(stat -c "%D %i" "$f" 2>/dev/null) || continue; d=$((0x$1)); k=$(printf "%02x:%02x:%s" $(( (d >> 8) & 4095 | (d >> 32) & ~4095 )) $(( d & 255 | (d >> 12) & ~255 )) $2); grep -q "WRITE *[0-9]* $k " /proc/locks && return 0; done; return 1; }; ` +
		`pp_wait_apt() { i=0; while pp_apt_locked; do i=$((i+1)); if [ "$i" -eq 1 ]; then echo "[patchpilot] another package manager process holds the apt lock - waiting for it to finish"; fi; if [ "$i" -ge 60 ]; then echo "[patchpilot] gave up waiting for the apt lock after 10 minutes"; return 0; fi; sleep 10; done; return 0; }; `
}

// aptSecurityMirror is a shell preamble (run in the same sh invocation, before
// the apt command) that works around security.ubuntu.com being Cloudflare-
// fronted and unreachable on some networks. The symptom is specific and nasty:
// the TCP handshake to Cloudflare succeeds, but bulk index downloads crawl to a
// few KB/s and time out (an MTU/PMTUD black hole), so `apt-get update` exits
// 100 with "Connection timed out [IP: 172.66.x.x]" even though the host's
// primary mirror served every other index in seconds. Ubuntu updates then fail
// wholesale while Debian (different security host) is fine.
//
// The workaround engages ONLY when every one of these holds, so it can never
// make a working host worse — it fails closed to the host's existing behaviour:
//  1. the sources actually point -security at security.ubuntu.com;
//  2. a probe tool (curl/wget) is present — without one we can't verify, so we
//     leave the host untouched rather than guess;
//  3. security.ubuntu.com is confirmed UNREACHABLE for this host (a big index
//     fetched in a short window — a crawl or blackhole fails it, a healthy host
//     passes it and is left untouched);
//  4. a replacement mirror from the host's OWN sources is confirmed to actually
//     serve <codename>-security (we probe each candidate, so a partner/commented/
//     third-party "/ubuntu" URL that lacks the pocket is skipped, not chosen);
//  5. the temp source tree was actually built (mktemp succeeded).
//
// Only then is $PP_SRCOPT set, redirecting -security to that mirror for THIS apt
// invocation via Dir::Etc overrides. Nothing on the host is modified; the temp
// dir is removed on exit. The codename comes from UBUNTU_CODENAME first so Ubuntu
// derivatives (Mint/Pop!_OS) resolve the real base suite. Debian, Proxmox,
// ARM/ports and healthy hosts fall straight through with $PP_SRCOPT empty.
const aptSecurityMirror = `PP_SRCOPT=''; PP_TMP=''
trap '[ -n "$PP_TMP" ] && rm -rf "$PP_TMP"' EXIT
if grep -rqsE 'https?://security\.ubuntu\.com/ubuntu' /etc/apt/sources.list /etc/apt/sources.list.d/ 2>/dev/null; then
  PP_CN=$(. /etc/os-release 2>/dev/null; echo "${UBUNTU_CODENAME:-${VERSION_CODENAME:-}}")
  PP_TOOL=''; if command -v curl >/dev/null 2>&1; then PP_TOOL=curl; elif command -v wget >/dev/null 2>&1; then PP_TOOL=wget; fi
  if [ -n "$PP_CN" ] && [ -n "$PP_TOOL" ]; then
    pp_fetch() { if [ "$PP_TOOL" = curl ]; then curl -4 -sfL --max-time 8 -o /dev/null "$1"; else wget -q -T 8 -t 1 -O /dev/null "$1"; fi; }
    if ! pp_fetch "http://security.ubuntu.com/ubuntu/dists/${PP_CN}-security/main/binary-amd64/Packages.gz"; then
      PP_PRIMARY=''
      for c in $(grep -rhosE 'https?://[A-Za-z0-9._:-]+/ubuntu' /etc/apt/sources.list /etc/apt/sources.list.d/ 2>/dev/null | grep -v '://security\.ubuntu\.com/' | sort -u); do
        if pp_fetch "$c/dists/${PP_CN}-security/InRelease"; then PP_PRIMARY="$c"; break; fi
      done
      if [ -n "$PP_PRIMARY" ] && PP_TMP=$(mktemp -d); then
        mkdir -p "$PP_TMP/parts"; : > "$PP_TMP/list"
        [ -f /etc/apt/sources.list ] && sed -E "s#https?://security\.ubuntu\.com/ubuntu#$PP_PRIMARY#g" /etc/apt/sources.list > "$PP_TMP/list"
        for f in /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do [ -e "$f" ] || continue; sed -E "s#https?://security\.ubuntu\.com/ubuntu#$PP_PRIMARY#g" "$f" > "$PP_TMP/parts/$(basename "$f")"; done
        PP_SRCOPT="-o Dir::Etc::sourcelist=$PP_TMP/list -o Dir::Etc::sourceparts=$PP_TMP/parts"
        echo "patchpilot: security.ubuntu.com is unreachable on this host; routing ${PP_CN}-security via $PP_PRIMARY for this run"
      fi
    fi
  fi
fi
`

// UpdateCommand builds the full upgrade command, wrapped by the given sudo
// prefix (e.g. "sudo -n " or "" for a root session).
func UpdateCommand(mgr string, paths map[string]string, sudo string) string {
	aptGet := path(paths, "apt-get")
	switch mgr {
	case MgrApt, MgrAptProxmox:
		// $PP_SRCOPT (set by aptSecurityMirror) reroutes a Cloudflare-blackholed
		// security.ubuntu.com to the host's working mirror; empty otherwise.
		return aptLockWait() + aptSecurityMirror + fmt.Sprintf(
			"pp_wait_apt && %s%s $PP_SRCOPT%s%s update && pp_wait_apt && DEBIAN_FRONTEND=noninteractive %s%s $PP_SRCOPT%s%s -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold dist-upgrade && pp_wait_apt && %s%s%s -y autoremove",
			sudo, aptGet, aptAcquire, aptLock, sudo, aptGet, aptAcquire, aptLock, sudo, aptGet, aptLock)
	case MgrDNF:
		return sudo + path(paths, "dnf") + " -y upgrade"
	case MgrPacman:
		return sudo + path(paths, "pacman") + " -Syu --noconfirm"
	case MgrZypper:
		return sudo + path(paths, "zypper") + " -n update"
	case MgrApk:
		apk := path(paths, "apk")
		return fmt.Sprintf("%s%s update && %s%s upgrade", sudo, apk, sudo, apk)
	}
	return ""
}

// DryRunCommand simulates an upgrade without applying it.
func DryRunCommand(mgr string, paths map[string]string, sudo string) string {
	switch mgr {
	case MgrApt, MgrAptProxmox:
		aptGet := path(paths, "apt-get")
		apt := path(paths, "apt")
		return aptLockWait() + aptSecurityMirror + fmt.Sprintf("pp_wait_apt; %s%s $PP_SRCOPT"+aptAcquire+aptLock+" update >/dev/null 2>&1; pp_wait_apt; %s%s $PP_SRCOPT"+aptLock+" -s dist-upgrade; %s%s $PP_SRCOPT list --upgradable 2>/dev/null",
			sudo, aptGet, sudo, aptGet, sudo, apt)
	case MgrDNF:
		// check-update exits 100 when updates exist — not an error.
		return sudo + path(paths, "dnf") + " check-update; true"
	case MgrPacman:
		return sudo + path(paths, "pacman") + " -Sup 2>/dev/null; true"
	case MgrZypper:
		return sudo + path(paths, "zypper") + " -n list-updates"
	case MgrApk:
		apk := path(paths, "apk")
		return fmt.Sprintf("%s%s update >/dev/null 2>&1; %s%s -s upgrade", sudo, apk, sudo, apk)
	}
	return ""
}

// aptKernelPending exits 0 when the kernel the host will boot next is not the
// one it runs. /var/run/reboot-required only exists where Ubuntu's
// update-notifier is installed; Debian and Proxmox never create it, so a new
// kernel alone would never trigger the reboot. The kernel to boot is the
// Proxmox pin when one is set, otherwise the newest installed kernel of the
// running flavour (pve, amd64, cloud-amd64...). Without a pin, only a NEWER
// kernel counts, so a removed running kernel never reboots into an older one.
// A container sees no kernels in /boot and never reboots for this.
const aptKernelPending = `pp_run=$(uname -r); ` +
	`pp_fl=$(printf '%s' "$pp_run" | sed 's/^.*[0-9]-//'); ` +
	`pp_new=$(ls /boot 2>/dev/null | sed -n 's/^vmlinuz-//p' | grep -e "-$pp_fl\$" | sort -V | tail -n 1); ` +
	`pp_pin=""; [ -s /etc/kernel/proxmox-boot-pin ] && pp_pin=$(tr -d ' \n' < /etc/kernel/proxmox-boot-pin); ` +
	`if [ -n "$pp_pin" ]; then [ "$pp_pin" != "$pp_run" ]; ` +
	`else [ -n "$pp_new" ] && [ "$pp_new" != "$pp_run" ] && [ "$(printf '%s\n%s\n' "$pp_run" "$pp_new" | sort -V | tail -n 1)" = "$pp_new" ]; fi`

// RebootRequiredCommand exits 0 when the host needs a reboot. It is an sh
// script: run it with RunScript, the login shell may not be POSIX.
func RebootRequiredCommand(mgr string, paths map[string]string, sudo string) string {
	test := path(paths, "test")
	switch mgr {
	case MgrApt, MgrAptProxmox:
		return fmt.Sprintf("%s -f /var/run/reboot-required || { %s; }", test, aptKernelPending)
	case MgrDNF:
		return sudo + path(paths, "needs-restarting") + " -r >/dev/null 2>&1; test $? -eq 1"
	case MgrPacman:
		return `test "$(uname -r | sed 's/-[a-z]*$//')" != "$(pacman -Q linux 2>/dev/null | awk '{print $2}' | sed 's/\\.arch/.arch/')" `
	case MgrZypper:
		return `test "$(uname -r)" != "$(rpm -q --qf '%{VERSION}-%{RELEASE}' kernel-default 2>/dev/null)"`
	case MgrApk:
		return fmt.Sprintf("%s -f /var/run/reboot-required", test)
	}
	return "false"
}

// ---- sudoers ----------------------------------------------------------------

// SudoersContent renders the least-privilege drop-in for /etc/sudoers.d.
// Absolute paths only, no wildcards; reboot verbs are argument-constrained.
// Sorted for determinism (so repair-sudoers is idempotent).
func SudoersContent(user, mgr string, paths map[string]string) string {
	cmds := map[string]bool{}
	for _, b := range sudoersBinaries(mgr) {
		if p := paths[b]; strings.HasPrefix(p, "/") {
			cmds[p] = true
		}
	}
	if p := paths["test"]; strings.HasPrefix(p, "/") {
		cmds[p] = true
	}
	if mgr == MgrDNF {
		if p := paths["needs-restarting"]; strings.HasPrefix(p, "/") {
			cmds[p] = true
		}
	}
	// Plain path-only entries.
	var list []string
	for c := range cmds {
		list = append(list, c)
	}
	sort.Strings(list)
	// Argument-constrained reboot verbs.
	systemctl := path(paths, "systemctl")
	shutdown := path(paths, "shutdown")
	reboot := path(paths, "reboot")
	if strings.HasPrefix(reboot, "/") {
		list = append(list, reboot)
	}
	if strings.HasPrefix(systemctl, "/") {
		list = append(list, systemctl+" reboot")
	}
	if strings.HasPrefix(shutdown, "/") {
		list = append(list, shutdown+" -r now")
	}
	return fmt.Sprintf("%s ALL=(ALL) NOPASSWD: %s\n", user, strings.Join(list, ", "))
}

// RebootCommand issues an explicit reboot (never called automatically).
func RebootCommand(paths map[string]string, sudo string) string {
	return sudo + path(paths, "systemctl") + " reboot"
}

// InstallSudoCommand installs the sudo package — used only when onboarding a
// root host that doesn't have it, so the managed account can be granted
// NOPASSWD access. Runs as root (no sudo prefix).
func InstallSudoCommand(mgr string) string {
	switch mgr {
	case MgrApt, MgrAptProxmox:
		return "apt-get update >/dev/null 2>&1; DEBIAN_FRONTEND=noninteractive apt-get install -y sudo"
	case MgrDNF:
		return "dnf install -y sudo"
	case MgrPacman:
		return "pacman -Sy --noconfirm sudo"
	case MgrZypper:
		return "zypper -n install sudo"
	case MgrApk:
		return "apk add sudo"
	}
	return ""
}

// ---- dry-run parsing --------------------------------------------------------

// DryRunResult is the parsed outcome of a simulate command. Counts are
// heuristic and locale-sensitive; RawOutput is authoritative.
type DryRunResult struct {
	PackagesUpgraded int    `json:"packagesUpgraded"`
	PackagesRemoved  int    `json:"packagesRemoved"`
	RebootRequired   bool   `json:"rebootRequired"`
	Summary          string `json:"summary"`
	RawOutput        string `json:"rawOutput"`
}

var (
	aptInst    = regexp.MustCompile(`(?m)^Inst `)
	aptRemv    = regexp.MustCompile(`(?m)^Remv `)
	apkChange  = regexp.MustCompile(`(?m)^\s*\(\d+/\d+\)\s+(Upgrading|Installing)`)
	pacmanLine = regexp.MustCompile(`(?m)^\S+/\S+`)
)

// ParseDryRun turns simulate output into counts.
func ParseDryRun(mgr, output string) DryRunResult {
	res := DryRunResult{RawOutput: output}
	switch mgr {
	case MgrApt, MgrAptProxmox:
		res.PackagesUpgraded = len(aptInst.FindAllString(output, -1))
		res.PackagesRemoved = len(aptRemv.FindAllString(output, -1))
	case MgrDNF:
		// Lines after "Last metadata" that look like "name.arch  ver  repo".
		res.PackagesUpgraded = countDNF(output)
	case MgrPacman:
		res.PackagesUpgraded = len(pacmanLine.FindAllString(output, -1))
	case MgrZypper:
		res.PackagesUpgraded = strings.Count(output, "\nv | ") + strings.Count(output, "The following ")
		res.PackagesUpgraded = countZypper(output)
	case MgrApk:
		res.PackagesUpgraded = len(apkChange.FindAllString(output, -1))
	}
	if res.PackagesUpgraded > 0 {
		res.Summary = fmt.Sprintf("%d update(s) available", res.PackagesUpgraded)
	} else {
		res.Summary = "up to date"
	}
	return res
}

func countDNF(output string) int {
	n := 0
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && strings.Contains(f[0], ".") && !strings.HasPrefix(line, " ") &&
			!strings.HasPrefix(line, "Last") && !strings.HasPrefix(line, "Obsoleting") {
			// crude: name.arch version repo
			if strings.ContainsAny(f[1], "0123456789") {
				n++
			}
		}
	}
	return n
}

func countZypper(output string) int {
	n := 0
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "v | ") { // zypper table rows for updates
			n++
		}
	}
	return n
}
