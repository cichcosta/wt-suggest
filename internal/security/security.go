package security

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

var (
	ansiCSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiOSC = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

	hardBlockPatterns = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
		regexp.MustCompile(`(?i)\bexport\s+[A-Z0-9_]*(KEY|SECRET|TOKEN|PASS|PWD)\s*=`),
		regexp.MustCompile(`(?i)\bcat\s+[^\n]*(\.env|id_rsa|id_ed25519|\.pem|\.p12|credentials)`),
	}

	redactRules = []struct {
		re   *regexp.Regexp
		repl string
	}{
		// URLs with embedded credentials: scheme://user:pass@host
		{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@]+):([^/\s@]+)@`), `${1}[REDACTED]@`},
		// Bearer / Basic auth headers
		{regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]{8,}`), `${1} [REDACTED]`},
		// Well-known API token prefixes
		{regexp.MustCompile(`\b(gsk_|AIza|sk-[a-zA-Z0-9-]*|ghp_|gho_|ghu_|glpat-|xox[baprs]-|AKIA)[A-Za-z0-9._-]{8,}`), `[REDACTED_TOKEN]`},
		// CLI flags carrying secrets
		{regexp.MustCompile(`(?i)(--?(?:password|passwd|pass|pwd|token|secret|api[-_]?key|auth|cookie)\s+)(\S+)`), `${1}[REDACTED]`},
		// key=value or key: value secrets
		{regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|jwt|cookie)\s*([=:])\s*("[^"]*"|'[^']*'|\S+)`), `${1}${2}[REDACTED]`},
		// RFC1918 private IPv4 addresses
		{regexp.MustCompile(`\b(?:10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3})\b`), `[PRIVATE_IP]`},
		// Email addresses
		{regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`), `[EMAIL]`},
	}

	vpnIfacePrefixes = []string{
		"tun", "tap", "wg", "ppp", "vpn", "ipsec", "tailscale", "cscotun", "gpd", "gp",
	}
)

// StripANSI removes terminal CSI and OSC escape sequences.
func StripANSI(s string) string {
	s = ansiCSI.ReplaceAllString(s, "")
	s = ansiOSC.ReplaceAllString(s, "")
	return s
}

// Sanitize strips ANSI escapes, checks hard-block patterns (private keys / secret dumps),
// redacts sensitive tokens/IPs/emails, and truncates to maxChars from the end.
// Returns (sanitized, blocked).
func Sanitize(text string, maxChars int) (string, bool) {
	cleaned := StripANSI(text)
	for _, re := range hardBlockPatterns {
		if re.MatchString(cleaned) {
			return "", true
		}
	}
	for _, rule := range redactRules {
		cleaned = rule.re.ReplaceAllString(cleaned, rule.repl)
	}
	if maxChars > 0 && len(cleaned) > maxChars {
		cleaned = cleaned[len(cleaned)-maxChars:]
	}
	return cleaned, false
}

// IsVPNActive checks Linux network interfaces, GlobalProtect lock PID, and active NetworkManager VPNs.
func IsVPNActive() bool {
	entries, err := os.ReadDir("/sys/class/net")
	if err == nil {
		for _, e := range entries {
			name := e.Name()
			for _, prefix := range vpnIfacePrefixes {
				if strings.HasPrefix(name, prefix) {
					return true
				}
			}
		}
	}

	if data, err := os.ReadFile("/var/run/gpclient.lock"); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 1 {
			if err := syscall.Kill(pid, 0); err == nil {
				return true
			}
		}
	}

	if nmcli, err := exec.LookPath("nmcli"); err == nil {
		out, err := exec.Command(nmcli, "-t", "-f", "TYPE", "connection", "show", "--active").Output()
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				t := strings.TrimSpace(line)
				if t == "vpn" || t == "wireguard" {
					return true
				}
			}
		}
	}

	return false
}

// RuntimeDir returns a user-private directory (0700) for transient IPC files.
// Always prefers XDG_RUNTIME_DIR, then /run/user/<uid>, then /tmp so WezTerm,
// wt-suggest, and Zsh agree on the exact same directory even without env vars.
func RuntimeDir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		cand := filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			base = cand
		} else {
			base = os.TempDir()
		}
	}
	dir := filepath.Join(base, "wt-suggest")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}
