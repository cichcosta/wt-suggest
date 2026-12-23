package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cichcosta/wt-suggest/internal/filter"
	"github.com/cichcosta/wt-suggest/internal/keyring"
	"github.com/cichcosta/wt-suggest/internal/llm"
	"github.com/cichcosta/wt-suggest/internal/security"
)

var version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "next":
		err = cmdNext(args)
	case "complete":
		err = cmdComplete(args)
	case "key":
		err = cmdKey(args)
	case "status":
		err = cmdStatus()
	case "check":
		err = cmdCheck(args)
	case "version", "-v", "--version":
		fmt.Printf("wt-suggest %s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown subcommand: %s\n", sub)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "[wt-suggest] %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`wt-suggest — Zero-RAM Warp-style automatic Next Command & inline parameter suggestions for WezTerm + Zsh

Usage:
  wt-suggest next     --pid <zsh_pid> --pane <pane_id> --cwd <dir> --exit <code> --cmd <last_cmd> --ctx <file> [--force]
  wt-suggest complete --buffer <line> --cwd <dir> [--pane <pane_id>]
  wt-suggest key      {set|rm|list} [groq|gemini|openrouter]
  wt-suggest status
  wt-suggest check    <sample text>
  wt-suggest version`)
}

func detectOSContext() string {
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				name := strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
				if name != "" {
					return name + " (Wayland, Zsh, Homebrew, podman, git, rg, fd, bat)"
				}
			}
		}
	}
	return "Linux (Wayland, Zsh, Homebrew, podman, git, rg, fd, bat)"
}

func listDirShort(cwd string, limit int) string {
	entries, err := os.ReadDir(cwd)
	if err != nil || len(entries) == 0 {
		return "(empty)"
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") && name != ".env.example" && name != ".gitignore" {
			continue
		}
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
		if len(names) >= limit {
			break
		}
	}
	if len(names) == 0 {
		return "(no visible entries)"
	}
	return strings.Join(names, ", ")
}

func vpnBlocked() bool {
	if os.Getenv("WT_ALLOW_VPN") == "1" {
		return false
	}
	return security.IsVPNActive()
}

func cmdNext(args []string) error {
	fs := flag.NewFlagSet("next", flag.ContinueOnError)
	pid := fs.Int("pid", 0, "Zsh PID to signal via SIGUSR2")
	pane := fs.String("pane", "0", "WezTerm pane ID")
	cwd := fs.String("cwd", "", "Current working directory")
	exitCode := fs.Int("exit", 0, "Last command exit code")
	lastCmd := fs.String("cmd", "", "Last executed command")
	ctxFile := fs.String("ctx", "", "Path to captured terminal screen file")
	force := fs.Bool("force", false, "Bypass heuristic filter")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *ctxFile == "" {
		return fmt.Errorf("--ctx file is required")
	}
	rawBytes, err := os.ReadFile(*ctxFile)
	_ = os.Remove(*ctxFile)
	if err != nil {
		return err
	}
	rawScreen := string(rawBytes)

	runDir, err := security.RuntimeDir()
	if err != nil {
		return err
	}

	// Keep a sanitized rolling snapshot per pane for `complete` context.
	if sanitizedSnap, blocked := security.Sanitize(rawScreen, 2000); !blocked {
		snapPath := filepath.Join(runDir, fmt.Sprintf("screen-%s.txt", sanitizeID(*pane)))
		_ = os.WriteFile(snapPath, []byte(sanitizedSnap), 0o600)
	}

	if vpnBlocked() {
		return nil
	}

	if !*force && !filter.ShouldTriggerNext(*lastCmd, *exitCode, rawScreen) {
		return nil
	}

	sanitized, blocked := security.Sanitize(rawScreen, 4500)
	if blocked {
		return nil
	}

	providers := llm.DefaultProviders(keyring.Lookup, false)
	if len(providers) == 0 {
		return nil
	}

	sysPrompt := fmt.Sprintf(
		"You are a Warp-style Next Command predictor for %s. "+
			"Inspect the recent terminal output, last command, exit code, and working directory. "+
			"Predict the SINGLE best next runnable Zsh command the user will most likely run next. "+
			"If an installer/tool printed next steps (e.g. adding to PATH, sourcing config, enabling a service, installing a dependency, git push --set-upstream), return the exact next unexecuted step adapted to the user's real paths and Zsh. "+
			"If the last command failed, return the corrected command. "+
			"If there is no clear or helpful next command, return exactly NONE. "+
			"Return ONLY the single-line Zsh command (or NONE) with NO explanation, NO markdown, NO backticks.",
		detectOSContext(),
	)

	userPrompt := fmt.Sprintf(
		"Working directory: %s\nLast command: %s\nExit code: %d\nRecent terminal screen:\n%s\n\nNext command (or NONE):",
		*cwd, *lastCmd, *exitCode, sanitized,
	)

	client := llm.NewClient(6 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 6500*time.Millisecond)
	defer cancel()

	suggestion, _, err := client.Query(ctx, providers, sysPrompt, userPrompt)
	if err != nil || suggestion == "" {
		return nil
	}

	// Do not suggest repeating the exact same command that just succeeded.
	if *exitCode == 0 && strings.TrimSpace(suggestion) == strings.TrimSpace(*lastCmd) {
		return nil
	}

	if *pid > 1 {
		fifoPath := filepath.Join(runDir, fmt.Sprintf("next-%d.fifo", *pid))
		// Open non-blocking write end of shell's permanent FIFO (instant zle -F wakeup, never blocks)
		if f, err := os.OpenFile(fifoPath, os.O_WRONLY|syscall.O_NONBLOCK, 0o600); err == nil {
			_, _ = f.WriteString(suggestion + "\n")
			_ = f.Close()
		} else {
			// Fallback to file + SIGUSR2 if FIFO is not present
			outPath := filepath.Join(runDir, fmt.Sprintf("next-%d.txt", *pid))
			tmpPath := outPath + ".tmp"
			if err := os.WriteFile(tmpPath, []byte(suggestion+"\n"), 0o600); err != nil {
				return err
			}
			if err := os.Rename(tmpPath, outPath); err != nil {
				return err
			}
			_ = syscall.Kill(*pid, syscall.SIGUSR2)
		}
	} else {
		fmt.Println(suggestion)
	}
	return nil
}

func cmdComplete(args []string) error {
	fs := flag.NewFlagSet("complete", flag.ContinueOnError)
	buffer := fs.String("buffer", "", "Current Zsh input buffer")
	cwd := fs.String("cwd", "", "Current working directory")
	pane := fs.String("pane", "0", "WezTerm pane ID")
	delayMs := fs.Int("delay", 0, "Debounce delay in milliseconds before querying")
	pidFile := fs.String("pidfile", "", "Optional debounce PID file (cancels prior pending worker)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	myPID := strconv.Itoa(os.Getpid())
	if *pidFile != "" {
		if oldBytes, err := os.ReadFile(*pidFile); err == nil {
			if oldPID, err := strconv.Atoi(strings.TrimSpace(string(oldBytes))); err == nil && oldPID > 1 && oldPID != os.Getpid() {
				_ = syscall.Kill(oldPID, syscall.SIGTERM)
			}
		}
		_ = os.WriteFile(*pidFile, []byte(myPID), 0o600)
	}

	if *delayMs > 0 {
		time.Sleep(time.Duration(*delayMs) * time.Millisecond)
		// Abort immediately if a newer keystroke superseded us while sleeping.
		if *pidFile != "" {
			if curBytes, err := os.ReadFile(*pidFile); err == nil && strings.TrimSpace(string(curBytes)) != myPID {
				return nil
			}
		}
	}

	buf := *buffer
	if len(strings.TrimSpace(buf)) < 3 {
		return nil
	}
	if vpnBlocked() {
		return nil
	}

	if *cwd == "" {
		*cwd, _ = os.Getwd()
	}

	sanitizedBuf, blocked := security.Sanitize(buf, 500)
	if blocked || sanitizedBuf != security.StripANSI(buf) {
		// Never send lines containing redacted secrets to cloud completion.
		return nil
	}

	screenSnippet := ""
	if runDir, err := security.RuntimeDir(); err == nil {
		snapPath := filepath.Join(runDir, fmt.Sprintf("screen-%s.txt", sanitizeID(*pane)))
		if b, err := os.ReadFile(snapPath); err == nil {
			s := string(b)
			if len(s) > 1200 {
				s = s[len(s)-1200:]
			}
			screenSnippet = s
		}
	}

	providers := llm.DefaultProviders(keyring.Lookup, true)
	if len(providers) == 0 {
		return nil
	}

	sysPrompt := fmt.Sprintf(
		"You are an inline terminal command/parameter autocompleter for %s. "+
			"Complete the user's partial Zsh command with the most useful realistic flags, subcommands, or paths from the current directory. "+
			"CRITICAL: Your output MUST start with the EXACT characters of the user's partial input verbatim, followed by the completion. "+
			"Return ONLY the single completed command line (or NONE if unsure) with NO explanation, NO markdown, NO backticks.",
		detectOSContext(),
	)

	userPrompt := fmt.Sprintf(
		"Working directory: %s\nFiles here: %s\nRecent screen context:\n%s\n\nPartial input (preserve prefix verbatim): %s",
		*cwd, listDirShort(*cwd, 35), screenSnippet, buf,
	)

	client := llm.NewClient(5 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 5500*time.Millisecond)
	defer cancel()

	cmd, _, err := client.Query(ctx, providers, sysPrompt, userPrompt)
	if err != nil || cmd == "" {
		return nil
	}

	if strings.HasPrefix(cmd, buf) && len(cmd) > len(buf) {
		fmt.Println(cmd)
	}
	return nil
}

func cmdKey(args []string) error {
	action := "list"
	if len(args) > 0 {
		action = args[0]
	}

	switch action {
	case "list", "status":
		fmt.Println("=== Encrypted GNOME Keyring Keys (wt-suggest) ===")
		for _, p := range keyring.ValidProviders {
			if keyring.Lookup(p) != "" {
				fmt.Printf("  - %-12s STORED (encrypted in keyring)\n", p+":")
			} else {
				fmt.Printf("  - %-12s not set\n", p+":")
			}
		}
		return nil

	case "set":
		if len(args) < 2 || !keyring.IsValidProvider(args[1]) {
			return fmt.Errorf("usage: wt-suggest key set [groq|gemini|openrouter]")
		}
		provider := args[1]
		fmt.Fprintf(os.Stderr, "Enter %s API key (hidden): ", provider)
		secret, err := readHiddenLine()
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		secret = strings.TrimSpace(secret)
		if secret == "" {
			return fmt.Errorf("empty key aborted")
		}
		if err := keyring.Store(provider, secret); err != nil {
			return err
		}
		fmt.Printf("[wt-suggest] Stored '%s' encrypted in GNOME Keyring.\n", provider)
		return nil

	case "rm", "remove", "del":
		if len(args) < 2 || !keyring.IsValidProvider(args[1]) {
			return fmt.Errorf("usage: wt-suggest key rm [groq|gemini|openrouter]")
		}
		provider := args[1]
		if err := keyring.Remove(provider); err != nil {
			return err
		}
		fmt.Printf("[wt-suggest] Removed '%s' from GNOME Keyring.\n", provider)
		return nil

	default:
		return fmt.Errorf("usage: wt-suggest key {set|rm|list} [groq|gemini|openrouter]")
	}
}

func readHiddenLine() (string, error) {
	// Disable echo on TTY using stty so we keep zero external Go dependencies.
	sttyOff := exec.Command("stty", "-echo")
	sttyOff.Stdin = os.Stdin
	ttyEchoDisabled := sttyOff.Run() == nil
	if ttyEchoDisabled {
		defer func() {
			sttyOn := exec.Command("stty", "echo")
			sttyOn.Stdin = os.Stdin
			_ = sttyOn.Run()
		}()
	}
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func cmdStatus() error {
	vpnState := "inactive (cloud allowed after redaction)"
	if security.IsVPNActive() {
		if os.Getenv("WT_ALLOW_VPN") == "1" {
			vpnState = "ACTIVE (WT_ALLOW_VPN=1 override ON — secret redaction active)"
		} else {
			vpnState = "ACTIVE -> cloud paused automatically for security"
		}
	}

	providers := llm.DefaultProviders(keyring.Lookup, false)
	fastProviders := llm.DefaultProviders(keyring.Lookup, true)
	activeNext := "none (run: wt-suggest key set groq | gemini)"
	activeFast := "none"
	if len(providers) > 0 {
		activeNext = fmt.Sprintf("%s (%s)", providers[0].Name, providers[0].Model)
	}
	if len(fastProviders) > 0 {
		activeFast = fmt.Sprintf("%s (%s)", fastProviders[0].Name, fastProviders[0].Model)
	}

	fmt.Printf("=== wt-suggest %s (Zero-RAM WezTerm + Zsh Engine) ===\n", version)
	fmt.Printf("  Next Command Model:   %s\n", activeNext)
	fmt.Printf("  Inline Params Model:  %s\n", activeFast)
	fmt.Printf("  VPN Guardrail:        %s\n", vpnState)
	fmt.Printf("  Keyring Providers:    groq=%v  gemini=%v  openrouter=%v\n",
		keyring.Lookup("groq") != "",
		keyring.Lookup("gemini") != "",
		keyring.Lookup("openrouter") != "",
	)
	fmt.Println("  UX Controls:          automatic ghost-text -> Right Arrow (accept line) | Alt+Right (word)")
	fmt.Println("  Commands:             wt-suggest key set groq | wt-suggest status | wt-vpn-allow on|off")
	return nil
}

func cmdCheck(args []string) error {
	sample := strings.Join(args, " ")
	if security.IsVPNActive() {
		fmt.Println("VPN: ACTIVE (cloud paused by default)")
	} else {
		fmt.Println("VPN: inactive")
	}
	sanitized, blocked := security.Sanitize(sample, 4500)
	if blocked {
		fmt.Println("Sanitizer: HARD-BLOCKED (private key or credential dump detected)")
	} else {
		fmt.Printf("Sanitizer: %s\n", sanitized)
	}
	return nil
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return strconv.Itoa(os.Getpid())
	}
	return b.String()
}
