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
	"github.com/cichcosta/wt-suggest/internal/localcomp"
	"github.com/cichcosta/wt-suggest/internal/security"
)

var version = "0.2.0"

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
	case "specs":
		err = cmdSpecs(args)
	case "completion":
		err = cmdCompletion(args)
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
	fmt.Println(`wt-suggest — Zero-RAM Warp-style automatic Next Command & universal inline CLI suggestions for WezTerm + Zsh

Usage:
  wt-suggest <command> [flags]

Commands:
  next        Predict the next runnable command from recent terminal output
  complete    Generate an inline completion for a partial Zsh command buffer
  specs       Inspect or clear locally cached CLI completion specs
  completion  Generate shell completion script (zsh)
  key         Manage encrypted API keys in GNOME Keyring (groq|gemini|openrouter)
  status      Show local completion engines, optional Carapace status, LLM models, and VPN guardrail
  check       Test VPN detection and secret redaction offline
  version     Print wt-suggest version`)
}

func detectOSContext() string {
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				name := strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
				if name != "" {
					return name + " (Wayland, Zsh, mise, Homebrew, podman, git, rg, fd, bat)"
				}
			}
		}
	}
	return "Linux (Wayland, Zsh, mise, Homebrew, podman, git, rg, fd, bat)"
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

func superseded(pidFile, myPID string) bool {
	if pidFile == "" {
		return false
	}
	curBytes, err := os.ReadFile(pidFile)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(curBytes)) != myPID
}

func cmdNext(args []string) error {
	fs := flag.NewFlagSet("next", flag.ContinueOnError)
	pid := fs.Int("pid", 0, "Zsh PID for per-shell FIFO delivery")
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
		// Deliver exclusively via the shell's permanent FIFO (O_NONBLOCK so it never blocks).
		// Never send SIGUSR2 or any other signal to the shell process — if the FIFO is absent
		// or has no reader, silently drop the suggestion rather than risking terminating the tab.
		if f, err := os.OpenFile(fifoPath, os.O_WRONLY|syscall.O_NONBLOCK, 0o600); err == nil {
			_, _ = f.WriteString(suggestion + "\n")
			_ = f.Close()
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
	delayMs := fs.Int("delay", 0, "Debounce delay in milliseconds before cloud querying")
	pidFile := fs.String("pidfile", "", "Optional debounce PID file (cancels prior pending worker)")
	explain := fs.Bool("explain", false, "Print completion source on stderr for debugging")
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

	buf := *buffer
	if len(strings.TrimSpace(buf)) < 3 {
		return nil
	}
	if *cwd == "" {
		*cwd, _ = os.Getwd()
	}

	// Stage 1 debounce: brief pause (<= 60 ms) before running fast Local-First CLI completion.
	localDelay := *delayMs
	if localDelay > 60 {
		localDelay = 60
	}
	if localDelay > 0 {
		time.Sleep(time.Duration(localDelay) * time.Millisecond)
		if superseded(*pidFile, myPID) {
			return nil
		}
	}

	// Layers 1-3: Local-First universal CLI engine (native protocols -> optional carapace -> --help cache).
	// Runs 100% offline with zero network traffic, so it works even while corporate VPN is active.
	if os.Getenv("WT_DISABLE_LOCAL") != "1" {
		localCtx, localCancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		res := localcomp.Complete(localCtx, buf, *cwd)
		localCancel()
		if res.Line != "" && strings.HasPrefix(res.Line, buf) && len(res.Line) > len(buf) {
			if superseded(*pidFile, myPID) {
				return nil
			}
			if *explain {
				fmt.Fprintf(os.Stderr, "[wt-suggest] source=%s\n", res.Source)
			}
			fmt.Println(res.Line)
			return nil
		}
	}

	// Stage 2 debounce: wait the remaining delay before making any cloud LLM API request.
	remDelay := *delayMs - localDelay
	if remDelay > 0 {
		time.Sleep(time.Duration(remDelay) * time.Millisecond)
		if superseded(*pidFile, myPID) {
			return nil
		}
	}

	// Layer 4: Cloud LLM fallback (paused automatically when VPN is active).
	if vpnBlocked() {
		return nil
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

	cliHints := localcomp.PromptHints(buf)
	hintBlock := ""
	if cliHints != "" {
		hintBlock = "\nKnown real CLI options (prefer these over guessing): " + cliHints
	}

	sysPrompt := fmt.Sprintf(
		"You are an inline terminal command/parameter autocompleter for %s. "+
			"Complete the user's partial Zsh command with the most useful realistic flags, subcommands, or paths from the current directory. "+
			"CRITICAL: Your output MUST start with the EXACT characters of the user's partial input verbatim, followed by the completion. "+
			"Return ONLY the single completed command line (or NONE if unsure) with NO explanation, NO markdown, NO backticks.",
		detectOSContext(),
	)

	userPrompt := fmt.Sprintf(
		"Working directory: %s\nFiles here: %s%s\nRecent screen context:\n%s\n\nPartial input (preserve prefix verbatim): %s",
		*cwd, listDirShort(*cwd, 35), hintBlock, screenSnippet, buf,
	)

	client := llm.NewClient(5 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 5500*time.Millisecond)
	defer cancel()

	cmd, provName, err := client.Query(ctx, providers, sysPrompt, userPrompt)
	if err != nil || cmd == "" {
		return nil
	}

	if strings.HasPrefix(cmd, buf) && len(cmd) > len(buf) {
		if *explain {
			fmt.Fprintf(os.Stderr, "[wt-suggest] source=llm:%s\n", provName)
		}
		fmt.Println(cmd)
	}
	return nil
}

func cmdSpecs(args []string) error {
	action := "list"
	if len(args) > 0 {
		action = args[0]
	}

	switch action {
	case "list":
		dir, _ := localcomp.CacheDir()
		items, err := localcomp.ListCachedSpecs()
		if err != nil {
			return err
		}
		fmt.Printf("=== Cached CLI Specs (%s) ===\n", dir)
		if len(items) == 0 {
			fmt.Println("  (none yet — specs are cached automatically as you type)")
			return nil
		}
		for _, it := range items {
			proto := string(it.Protocol)
			if proto == "" {
				proto = "help-only"
			}
			fmt.Printf("  - %-18s protocol=%-11s subcommands=%-3d flags=%-3d (%s)\n",
				it.Command, proto, it.SubCount, it.FlagCount, it.BinaryPath)
		}
		return nil

	case "clear":
		n, err := localcomp.ClearCachedSpecs()
		if err != nil {
			return err
		}
		fmt.Printf("[wt-suggest] Cleared %d cached spec file(s).\n", n)
		return nil

	case "inspect":
		if len(args) < 2 {
			return fmt.Errorf("usage: wt-suggest specs inspect <command>")
		}
		spec, err := localcomp.InspectCommand(args[1])
		if err != nil {
			return fmt.Errorf("command '%s' not found in PATH", args[1])
		}
		fmt.Printf("Command:  %s\n", spec.Command)
		fmt.Printf("Binary:   %s\n", spec.BinaryPath)
		fmt.Printf("Protocol: %s\n", spec.Protocol)
		if spec.Help != nil {
			fmt.Printf("Subcommands (%d):", len(spec.Help.Subcommands))
			for i, s := range spec.Help.Subcommands {
				if i >= 12 {
					fmt.Printf(" ...")
					break
				}
				fmt.Printf(" %s", s.Value)
			}
			fmt.Println()
			fmt.Printf("Flags (%d):", len(spec.Help.Flags))
			for i, f := range spec.Help.Flags {
				if i >= 12 {
					fmt.Printf(" ...")
					break
				}
				fmt.Printf(" %s", f.Value)
			}
			fmt.Println()
		}
		return nil

	default:
		return fmt.Errorf("usage: wt-suggest specs {list|clear|inspect <cmd>}")
	}
}

func cmdCompletion(args []string) error {
	shell := "zsh"
	if len(args) > 0 {
		shell = args[0]
	}
	if shell != "zsh" {
		return fmt.Errorf("unsupported shell '%s' (supported: zsh)", shell)
	}
	fmt.Print(`#compdef wt-suggest

_wt-suggest() {
  local -a commands key_actions specs_actions providers
  commands=(
    'status:Show active local engines, optional Carapace status, LLM models, and VPN guardrail'
    'complete:Generate an inline completion for a partial command buffer'
    'next:Predict the next runnable command from terminal output'
    'specs:Inspect or clear locally cached CLI completion specs'
    'completion:Generate shell completion script (zsh)'
    'key:Manage encrypted API keys in GNOME Keyring'
    'check:Test VPN detection and secret redaction offline'
    'version:Print wt-suggest version'
  )
  key_actions=(
    'set:Store an encrypted API key in GNOME Keyring'
    'rm:Remove an API key from GNOME Keyring'
    'list:List configured API key providers'
  )
  specs_actions=(
    'list:List all locally cached CLI specs'
    'inspect:Inspect detected protocol and parsed flags for a CLI'
    'clear:Clear the local CLI spec cache'
  )
  providers=(groq gemini openrouter)

  if (( CURRENT == 2 )); then
    _describe 'command' commands
    return
  fi

  case "$words[2]" in
    key)
      if (( CURRENT == 3 )); then
        _describe 'action' key_actions
      elif (( CURRENT == 4 )); then
        _describe 'provider' providers
      fi
      ;;
    specs)
      if (( CURRENT == 3 )); then
        _describe 'action' specs_actions
      elif (( CURRENT == 4 )) && [[ "$words[3]" == "inspect" ]]; then
        _command_names -e
      fi
      ;;
    completion)
      (( CURRENT == 3 )) && _values 'shell' zsh
      ;;
    complete)
      _arguments \
        '--buffer[Partial command line]:buffer:' \
        '--cwd[Working directory]:dir:_directories' \
        '--pane[WezTerm pane ID]:pane:' \
        '--delay[Debounce delay in ms]:ms:' \
        '--pidfile[Debounce PID file]:file:_files' \
        '--explain[Print completion source on stderr]'
      ;;
  esac
}

if [ "$funcstack[1]" = "_wt-suggest" ]; then
  _wt-suggest "$@"
else
  compdef _wt-suggest wt-suggest
fi
`)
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
			vpnState = "ACTIVE -> cloud paused (local CLI engine remains active)"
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

	cara := localcomp.DetectCarapace()
	caraStatus := fmt.Sprintf("not installed (optional — run install.sh --with-carapace for %s, 1,000+ CLI specs)", localcomp.HomologatedCarapaceVersion)
	if cara.Disabled {
		caraStatus = "disabled via WT_DISABLE_CARAPACE=1"
	} else if cara.Installed && cara.Compatible {
		caraStatus = fmt.Sprintf("ACTIVE (%s, %d completers, silent JSON mode)", cara.RawVersion, cara.CompleterCount)
		if cara.Warning != "" {
			caraStatus += " [WARN: " + cara.Warning + "]"
		}
	} else if cara.Installed {
		caraStatus = fmt.Sprintf("SKIPPED (%s — %s)", cara.RawVersion, cara.Warning)
	}

	cachedCount := 0
	if list, err := localcomp.ListCachedSpecs(); err == nil {
		cachedCount = len(list)
	}
	cacheDir, _ := localcomp.CacheDir()

	fmt.Printf("=== wt-suggest %s (Zero-RAM WezTerm + Zsh Engine) ===\n", version)
	fmt.Println("  Local Engine (offline & VPN-safe):")
	fmt.Println("    1. Native Protocols:  usage-argv (mise), Cobra (__complete), Clap (COMPLETE=zsh)")
	fmt.Printf("    2. Optional Carapace: %s\n", caraStatus)
	fmt.Printf("    3. --help Spec Cache: %d cached CLI(s) (%s)\n", cachedCount, cacheDir)
	fmt.Println("  Cloud AI Fallback:")
	fmt.Printf("    Next Command Model:   %s\n", activeNext)
	fmt.Printf("    Inline Params Model:  %s\n", activeFast)
	fmt.Printf("    VPN Guardrail:        %s\n", vpnState)
	fmt.Printf("    Keyring Providers:    groq=%v  gemini=%v  openrouter=%v\n",
		keyring.Lookup("groq") != "",
		keyring.Lookup("gemini") != "",
		keyring.Lookup("openrouter") != "",
	)
	fmt.Println("  UX Controls:            automatic ghost-text -> Right Arrow (accept line) | Alt+Right (word)")
	fmt.Println("  Commands:               wt-suggest status | wt-suggest specs list | wt-suggest key set gemini | wt-vpn-allow on|off")
	return nil
}

func cmdCheck(args []string) error {
	sample := strings.Join(args, " ")
	if security.IsVPNActive() {
		fmt.Println("VPN: ACTIVE (cloud paused by default; local CLI completion remains active)")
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
