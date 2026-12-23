# Architecture

`wt-suggest` decouples **screen capture** (handled natively by WezTerm) from **prompt rendering** (handled natively by Zsh ZLE) using a short-lived Go binary with zero background daemon overhead.

## Signal & IPC Flow

```mermaid
sequenceDiagram
    participant User
    participant Zsh as Zsh (ZLE / precmd)
    participant WezTerm as WezTerm (Lua)
    participant Go as wt-suggest (Go)
    participant LLM as Cloud LLM (Groq / Gemini)

    User->>Zsh: Runs command (e.g. installer / failing cmd)
    Zsh->>WezTerm: OSC 1337 SetUserVar=wt_done (pid|exit|cmd)
    Note over Zsh: Prompt returns immediately (0 ms)
    WezTerm->>WezTerm: pane:get_lines_as_text(60) -> tmpfs ctx file
    WezTerm->>Go: background_child_process(wt-suggest next ...)
    Go->>Go: Local filter + VPN check + ANSI strip + secret redaction
    Go->>LLM: HTTPS POST (timeout 4s, key from GNOME Keyring)
    LLM-->>Go: Single-line next command (or NONE)
    Go->>Zsh: Write to $XDG_RUNTIME_DIR/wt-suggest/next-<pid>.fifo (O_NONBLOCK -> zle -F)
    Zsh->>User: Render gray ghost-text in POSTDISPLAY (only if BUFFER is empty)
    User->>Zsh: Right Arrow -> accepts line into BUFFER
```

## Inline Parameter Completion Flow (350 ms Debounce)

```mermaid
sequenceDiagram
    participant User
    participant Zsh as Zsh (line-pre-redraw / zle -F)
    participant Go as wt-suggest complete
    participant LLM as Fast LLM (llama-3.1-8b / gemini-flash-lite)

    User->>Zsh: Types new command (no local atuin/history match)
    Zsh->>Zsh: Cancel prior debounce job; start 350 ms timer
    Zsh->>Go: Async subshell via zle -F (buffer + cwd + rolling screen snapshot)
    Go->>Go: VPN check + secret check + fast os.ReadDir(cwd)
    Go->>LLM: HTTPS POST (strict verbatim prefix constraint)
    LLM-->>Go: Completed command starting with exact buffer
    Go-->>Zsh: stdout -> _wt_complete_cb
    Zsh->>User: Verify BUFFER unchanged -> render suffix in POSTDISPLAY
```

## Design Decisions

1. **Why WezTerm OSC 1337 instead of a PTY proxy (`script` / Go PTY)?**
   - A PTY proxy wraps every shell session, adds latency to high-output commands, complicates exit handling, and keeps a persistent Go runtime in RAM per tab.
   - WezTerm already maintains the full scrollback buffer in memory; `pane:get_lines_as_text(60)` extracts it in microseconds with zero PTY overhead.
2. **Why `SIGUSR2` instead of `SIGUSR1`?**
   - `SIGUSR1` is commonly reserved for live terminal theme reloads (e.g. Dark/Light sync). Using `SIGUSR2` guarantees zero collision.
3. **Why Go stdlib only (`go.mod` with zero external dependencies)?**
   - Instant, deterministic compilation (`< 2s`) on both Fedora and Void Linux (glibc) without supply-chain bloat or vendor churn.
4. **Why GNOME Keyring (`secret-tool`) + VPN Auto-Pause?**
   - Corporate workstations frequently switch between personal work and corporate VPN tunnels. Pausing cloud uploads automatically on any `tun*`/`wg*`/`gpd*`/`gp*` interface prevents accidental leakage of internal terminal output.
