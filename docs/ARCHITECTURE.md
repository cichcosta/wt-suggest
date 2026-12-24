# Architecture

`wt-suggest` decouples **screen capture** (WezTerm), **prompt rendering** (Zsh ZLE), and **completion / prediction** (short-lived Go binary) so idle RAM overhead is **0 MB** and interactive typing never blocks.

## 1. Universal Local-First Inline Completion (`wt-suggest complete`)

```mermaid
sequenceDiagram
    participant User
    participant Zsh as Zsh (line-pre-redraw / zle -F)
    participant Go as wt-suggest complete
    participant Local as Local Engine (Offline)
    participant LLM as Cloud LLM (Optional)

    User->>Zsh: Types partial command (no local history match)
    Zsh->>Go: Async worker via zle -F (buffer + cwd + pidfile)
    Note over Go: Stage 1 debounce (<= 60 ms)
    Go->>Local: Layer 1: Native protocol (mise usage-argv / Cobra / Clap)
    alt No Layer 1 match
        Go->>Local: Layer 2: Optional Carapace JSON (if 1.x installed)
    end
    alt No Layer 2 match
        Go->>Local: Layer 3: Cached --help auto-introspector (< 2 ms)
    end
    alt Local match found
        Local-->>Go: Completion line (works on VPN & offline)
        Go-->>Zsh: stdout -> POSTDISPLAY ghost-text
    else No local match
        Note over Go: Stage 2 debounce (remaining delay to 250 ms)
        Go->>Go: VPN guardrail + secret sanitizer + attach --help hints
        Go->>LLM: HTTPS POST (strict verbatim prefix constraint)
        LLM-->>Go: Completed line
        Go-->>Zsh: stdout -> POSTDISPLAY ghost-text
    end
    User->>Zsh: Right Arrow (line) or Alt+Right (word)
```

## 2. Automatic Next Command (`wt-suggest next`)

```mermaid
sequenceDiagram
    participant User
    participant Zsh as Zsh (precmd / FIFO zle -F)
    participant WezTerm as WezTerm (Lua)
    participant Go as wt-suggest next
    participant LLM as Cloud LLM

    User->>Zsh: Runs command (e.g. installer or failing command)
    Zsh->>WezTerm: OSC 1337 SetUserVar=wt_done (pid|exit|seq|cmd)
    Note over Zsh: Prompt returns immediately (0 ms)
    WezTerm->>WezTerm: pane:get_lines_as_text(60) -> private ctx file (0600)
    WezTerm->>Go: background_child_process(wt-suggest next ...)
    Go->>Go: Local filter + VPN guardrail + ANSI strip + secret redaction
    Go->>LLM: HTTPS POST (key from GNOME Keyring)
    LLM-->>Go: Single-line next command (or NONE)
    Go->>Zsh: Non-blocking write to $XDG_RUNTIME_DIR/wt-suggest/next-<pid>.fifo
    Zsh->>User: Render gray ghost-text in POSTDISPLAY (only if BUFFER is empty)
    User->>Zsh: Right Arrow -> accepts line into BUFFER
```

## Key Design Decisions

1. **Why Local-First before Cloud LLM?**
   - Deterministic CLI subcommands and flags (`mise`, `podman`, `git`, `rg`, internal tools) should resolve in milliseconds, never hallucinate flags, and keep working while corporate VPN pauses cloud requests.
   - Cloud AI is reserved for what static completions cannot do: next-command prediction from screen output, error recovery, and multi-argument/piped commands.
2. **Why is Carapace strictly optional and version-checked?**
   - Calling `carapace <cmd> export <cmd> ...` as a stateless JSON backend avoids hijacking Zsh `Tab` / `fzf-tab` while adding 1,000+ curated specs for users who opt in.
   - `wt-suggest` validates `carapace --version` against tested major `1.x` (homologated `1.8.6`) and gracefully degrades to the built-in `--help` cache if Carapace is absent, incompatible, or returns an unexpected payload.
3. **Why a per-shell FIFO instead of signals (`SIGUSR2`)?**
   - Each interactive shell owns `$XDG_RUNTIME_DIR/wt-suggest/next-<pid>.fifo` (`0600`) monitored by `zle -F`, guarded by `ZSH_SUBSHELL == 0` in `zshexit`.
   - `wt-suggest` writes with `O_NONBLOCK` and never sends signals to the shell PID, eliminating any possibility of terminating a tab on race conditions.
4. **Why Go stdlib only (`go.mod` with zero third-party dependencies)?**
   - Fast, reproducible static builds on Fedora, Void Linux (glibc), and any Linux workstation with minimal supply-chain surface.
