# integrations/zsh/wt-suggest.zsh
# Zero-RAM Warp-style automatic Next Command + inline parameter ghost-text for WezTerm + Zsh.
# UX: suggestions appear automatically in gray ghost-text -> Right Arrow accepts line, Alt+Right accepts next word.

[[ -o interactive ]] || return 0
command -v wt-suggest >/dev/null 2>&1 || return 0

if [[ -n "${XDG_RUNTIME_DIR:-}" ]]; then
    typeset -g _WT_RUN_DIR="${XDG_RUNTIME_DIR}/wt-suggest"
elif [[ -d "/run/user/${UID}" ]]; then
    typeset -g _WT_RUN_DIR="/run/user/${UID}/wt-suggest"
else
    typeset -g _WT_RUN_DIR="/tmp/wt-suggest"
fi
mkdir -p "$_WT_RUN_DIR" 2>/dev/null && chmod 700 "$_WT_RUN_DIR" 2>/dev/null || true

typeset -g _WT_LAST_CMD=""
typeset -g _WT_RAN_CMD=0
typeset -g _WT_SEQ=0
typeset -g _WT_GHOST_NEXT=""
typeset -g _WT_GHOST_AI=""
typeset -g _WT_PENDING_NEXT=""
typeset -g _WT_PENDING_AI=""
typeset -g _WT_PENDING_AI_BUF=""
typeset -g _WT_LAST_BUF=""
typeset -g _WT_DEBOUNCE_FD=""
typeset -g _WT_DEBOUNCE_BUF=""
typeset -g _WT_NEXT_FIFO="$_WT_RUN_DIR/next-$$.fifo"
typeset -g _WT_NEXT_FD=""
typeset -g _WT_PIDFILE="$_WT_RUN_DIR/debounce-$$.pid"
typeset -g WT_SUGGEST_DEBOUNCE_MS="${WT_SUGGEST_DEBOUNCE_MS:-250}"
typeset -g WT_SUGGEST_ENABLED="${WT_SUGGEST_ENABLED:-1}"

# Must ONLY be called inside a ZLE widget context (where POSTDISPLAY & region_highlight are writable)
_wt_clear_highlight() {
    region_highlight=(${region_highlight:#*memo=wt-suggest*})
}

_wt_apply_ghost() {
    local text="$1"
    _wt_clear_highlight
    if [[ -n "$text" ]]; then
        POSTDISPLAY="$text"
        local start=${#BUFFER}
        local end=$(( start + ${#text} ))
        region_highlight+=("${start} ${end} fg=8 memo=wt-suggest")
    else
        POSTDISPLAY=""
    fi
}

_wt_cancel_debounce() {
    if [[ -n "$_WT_DEBOUNCE_FD" ]]; then
        zle -F "$_WT_DEBOUNCE_FD" 2>/dev/null || true
        { exec {_WT_DEBOUNCE_FD}<&-; } 2>/dev/null || true
        _WT_DEBOUNCE_FD=""
    fi
    if [[ -r "$_WT_PIDFILE" ]]; then
        local old_pid=""
        IFS= read -r old_pid < "$_WT_PIDFILE" 2>/dev/null || true
        rm -f "$_WT_PIDFILE" 2>/dev/null || true
        if [[ "$old_pid" == <-> && "$old_pid" -gt 1 && "$old_pid" -ne "$$" ]]; then
            kill -TERM "$old_pid" 2>/dev/null || true
        fi
    fi
    _WT_DEBOUNCE_BUF=""
}

# 1. Emit OSC 1337 user-var to WezTerm on precmd (0 ms blocking)
_wt_preexec() {
    _wt_cancel_debounce
    _WT_GHOST_NEXT=""
    _WT_GHOST_AI=""
    _WT_PENDING_NEXT=""
    _WT_PENDING_AI=""
    _WT_LAST_BUF=""
    _WT_LAST_CMD="$1"
    _WT_RAN_CMD=1
}

_wt_precmd() {
    local ec=$?
    _wt_cancel_debounce
    _WT_GHOST_NEXT=""
    _WT_GHOST_AI=""
    _WT_PENDING_NEXT=""
    _WT_PENDING_AI=""
    _WT_LAST_BUF=""

    if (( _WT_RAN_CMD )) && [[ "$WT_SUGGEST_ENABLED" == "1" ]] && [[ -n "${WEZTERM_PANE:-}" ]]; then
        [[ -p "$_WT_NEXT_FIFO" ]] || _wt_init_next_fifo
        (( _WT_SEQ++ ))
        local cmd_clean="${_WT_LAST_CMD//$'\n'/ }"
        cmd_clean="${cmd_clean:0:240}"
        local payload
        payload="$(printf '%s|%s|%s|%s' "$$" "$ec" "$_WT_SEQ" "$cmd_clean" | base64 | tr -d '\r\n')"
        printf '\033]1337;SetUserVar=wt_done=%s\007' "$payload"
    fi
    _WT_RAN_CMD=0
}

autoload -Uz add-zsh-hook
add-zsh-hook preexec _wt_preexec
add-zsh-hook precmd _wt_precmd

# 2. Permanent per-shell FIFO + zle -F for instant Next Command delivery (100% reliable ZLE wakeup)
_wt_render_next() {
    local suggestion="$_WT_PENDING_NEXT"
    _WT_PENDING_NEXT=""
    [[ "$WT_SUGGEST_ENABLED" == "1" ]] || return 0
    if [[ -z "$BUFFER" && -n "$suggestion" ]]; then
        _WT_GHOST_NEXT="$suggestion"
        _WT_GHOST_AI=""
        _wt_apply_ghost "$suggestion"
        zle -R
    fi
}
zle -N _wt_render_next

_wt_next_fifo_cb() {
    local fd="$1"
    local suggestion=""
    IFS= read -r suggestion <&"$fd" || return 0
    [[ "$WT_SUGGEST_ENABLED" == "1" ]] || return 0
    [[ -n "$suggestion" ]] || return 0
    if [[ -o zle ]]; then
        _WT_PENDING_NEXT="$suggestion"
        zle _wt_render_next
    fi
}

_wt_init_next_fifo() {
    if [[ -n "$_WT_NEXT_FD" ]]; then
        zle -F "$_WT_NEXT_FD" 2>/dev/null || true
        { exec {_WT_NEXT_FD}<&-; } 2>/dev/null || true
        _WT_NEXT_FD=""
    fi
    rm -f "$_WT_NEXT_FIFO" 2>/dev/null || true
    if mkfifo -m 600 "$_WT_NEXT_FIFO" 2>/dev/null; then
        { exec {_WT_NEXT_FD}<>"$_WT_NEXT_FIFO"; } 2>/dev/null || _WT_NEXT_FD=""
        if [[ -n "$_WT_NEXT_FD" ]]; then
            zle -F "$_WT_NEXT_FD" _wt_next_fifo_cb
        fi
    fi
}
_wt_init_next_fifo

# 3. ZLE widget + zle -F callback for debounced inline parameter/flag completion
_wt_render_ai() {
    local full_cmd="$_WT_PENDING_AI"
    local expected="$_WT_PENDING_AI_BUF"
    _WT_PENDING_AI=""
    _WT_PENDING_AI_BUF=""

    [[ "$WT_SUGGEST_ENABLED" == "1" ]] || return 0
    if [[ -n "$full_cmd" && -n "$BUFFER" && "$BUFFER" == "$expected" && -z "$POSTDISPLAY" && "$CURSOR" -eq "${#BUFFER}" ]]; then
        if [[ "$full_cmd" == "$BUFFER"* && "${#full_cmd}" -gt "${#BUFFER}" ]]; then
            local suffix="${full_cmd#"$BUFFER"}"
            _WT_GHOST_AI="$suffix"
            _wt_apply_ghost "$suffix"
            zle -R
        fi
    fi
}
zle -N _wt_render_ai

_wt_complete_cb() {
    local fd="$1"
    local full_cmd=""
    IFS= read -r full_cmd <&"$fd" || true

    zle -F "$fd" 2>/dev/null || true
    { exec {fd}<&-; } 2>/dev/null || true
    _WT_DEBOUNCE_FD=""
    rm -f "$_WT_PIDFILE" 2>/dev/null || true

    local expected="$_WT_DEBOUNCE_BUF"
    _WT_DEBOUNCE_BUF=""

    if [[ -n "$full_cmd" && -o zle ]]; then
        _WT_PENDING_AI="$full_cmd"
        _WT_PENDING_AI_BUF="$expected"
        zle _wt_render_ai
    fi
}

# 4. ZLE redraw hook: keeps ghost-text synced with typing and schedules debounced AI completion
_wt_line_pre_redraw() {
    [[ "$WT_SUGGEST_ENABLED" == "1" ]] || return 0

    # Keep Next Command ghost-text intact on empty prompt
    if [[ -n "$_WT_GHOST_NEXT" && -z "$BUFFER" ]]; then
        if [[ "$POSTDISPLAY" != "$_WT_GHOST_NEXT" ]]; then
            _wt_apply_ghost "$_WT_GHOST_NEXT"
        fi
        return 0
    fi

    # If user is typing over a Next Command ghost-text: keep matching prefix or dismiss cleanly
    if [[ -n "$_WT_GHOST_NEXT" && -n "$BUFFER" ]]; then
        if [[ "$_WT_GHOST_NEXT" == "$BUFFER"* && "${#_WT_GHOST_NEXT}" -gt "${#BUFFER}" ]]; then
            local rem="${_WT_GHOST_NEXT#"$BUFFER"}"
            _wt_apply_ghost "$rem"
            _WT_LAST_BUF="$BUFFER"
            return 0
        else
            _WT_GHOST_NEXT=""
            _wt_clear_highlight
            if [[ -n "$POSTDISPLAY" && -z "${_ZSH_AUTOSUGGEST_LAST_SUGGESTION:-}" ]]; then
                POSTDISPLAY=""
            fi
        fi
    fi

    # Keep active AI inline suffix visible if buffer hasn't changed
    if [[ "$BUFFER" == "$_WT_LAST_BUF" ]]; then
        if [[ -n "$_WT_GHOST_AI" && -z "$POSTDISPLAY" ]]; then
            _wt_apply_ghost "$_WT_GHOST_AI"
        fi
        return 0
    fi
    _WT_LAST_BUF="$BUFFER"

    _wt_cancel_debounce
    if [[ -n "$_WT_GHOST_AI" ]]; then
        _WT_GHOST_AI=""
        _wt_clear_highlight
        POSTDISPLAY=""
    fi

    # Debounced inline AI parameter completion ONLY when:
    #   - buffer has >= 3 chars
    #   - cursor is at end of line
    #   - zsh-autosuggestions / atuin did NOT already supply a local suggestion (POSTDISPLAY is empty)
    if (( ${#BUFFER} >= 3 )) && (( CURSOR == ${#BUFFER} )) && [[ -z "$POSTDISPLAY" && -z "$_WT_GHOST_NEXT" ]]; then
        local req_buf="$BUFFER"
        local req_cwd="$PWD"
        local req_pane="${WEZTERM_PANE:-0}"
        _WT_DEBOUNCE_BUF="$req_buf"

        local fd
        exec {fd}< <(
            exec wt-suggest complete --delay "$WT_SUGGEST_DEBOUNCE_MS" --pidfile "$_WT_PIDFILE" --buffer "$req_buf" --cwd "$req_cwd" --pane "$req_pane" 2>/dev/null
        )
        _WT_DEBOUNCE_FD="$fd"
        zle -F "$fd" _wt_complete_cb
    fi
}

autoload -Uz add-zle-hook-widget
add-zle-hook-widget line-pre-redraw _wt_line_pre_redraw

# 5. Seamless Right Arrow / End / Alt+Right acceptance (coexists cleanly with zsh-autosuggestions)
_wt_accept_full_or_forward() {
    if [[ -n "$_WT_GHOST_NEXT" && -z "$BUFFER" ]]; then
        BUFFER="$_WT_GHOST_NEXT"
        CURSOR=${#BUFFER}
        _WT_GHOST_NEXT=""
        _wt_clear_highlight
        POSTDISPLAY=""
        _WT_LAST_BUF="$BUFFER"
        return 0
    fi
    if [[ -n "$_WT_GHOST_NEXT" && -n "$BUFFER" && "$_WT_GHOST_NEXT" == "$BUFFER"* ]]; then
        BUFFER="$_WT_GHOST_NEXT"
        CURSOR=${#BUFFER}
        _WT_GHOST_NEXT=""
        _wt_clear_highlight
        POSTDISPLAY=""
        _WT_LAST_BUF="$BUFFER"
        return 0
    fi
    if [[ -n "$_WT_GHOST_AI" && "$CURSOR" -eq "${#BUFFER}" ]]; then
        BUFFER+="$_WT_GHOST_AI"
        CURSOR=${#BUFFER}
        _WT_GHOST_AI=""
        _wt_clear_highlight
        POSTDISPLAY=""
        _WT_LAST_BUF="$BUFFER"
        return 0
    fi
    if (( $+functions[_zsh_autosuggest_accept] )) && [[ -n "$POSTDISPLAY" && "$CURSOR" -eq "${#BUFFER}" ]]; then
        zle autosuggest-accept
        return 0
    fi
    zle .forward-char
}

_wt_accept_word_or_forward() {
    local src=""
    if [[ -n "$_WT_GHOST_NEXT" && -z "$BUFFER" ]]; then
        src="$_WT_GHOST_NEXT"
    elif [[ -n "$_WT_GHOST_NEXT" && -n "$BUFFER" && "$_WT_GHOST_NEXT" == "$BUFFER"* ]]; then
        src="${_WT_GHOST_NEXT#"$BUFFER"}"
    elif [[ -n "$_WT_GHOST_AI" && "$CURSOR" -eq "${#BUFFER}" ]]; then
        src="$_WT_GHOST_AI"
    fi

    if [[ -n "$src" ]]; then
        local token=""
        if [[ "$src" =~ '^([[:space:]]*[^[:space:]]+)' ]]; then
            token="${match[1]}"
        else
            token="$src"
        fi
        BUFFER+="$token"
        CURSOR=${#BUFFER}
        local rem="${src#"$token"}"
        if [[ -n "$_WT_GHOST_NEXT" ]]; then
            [[ -n "$rem" ]] || _WT_GHOST_NEXT=""
        else
            _WT_GHOST_AI="$rem"
        fi
        _wt_apply_ghost "$rem"
        _WT_LAST_BUF="$BUFFER"
        return 0
    fi

    if (( $+functions[_zsh_autosuggest_partial_accept] )) && [[ -n "$POSTDISPLAY" && "$CURSOR" -eq "${#BUFFER}" ]]; then
        zle forward-word
        return 0
    fi
    zle .forward-word
}

zle -N _wt_accept_full_or_forward
zle -N _wt_accept_word_or_forward

bindkey '^[[C'  _wt_accept_full_or_forward
bindkey '^[OC'  _wt_accept_full_or_forward
bindkey '^[[F'  _wt_accept_full_or_forward
bindkey '^[OF'  _wt_accept_full_or_forward
bindkey '^[[1;3C' _wt_accept_word_or_forward
bindkey '^[f'     _wt_accept_word_or_forward

# 6. Cleanup per-PID transient files on shell exit (ONLY in the top-level shell, never subshells!)
_wt_zshexit() {
    (( ZSH_SUBSHELL == 0 )) || return 0
    _wt_cancel_debounce
    if [[ -n "$_WT_NEXT_FD" ]]; then
        zle -F "$_WT_NEXT_FD" 2>/dev/null || true
        { exec {_WT_NEXT_FD}<&-; } 2>/dev/null || true
    fi
    rm -f "$_WT_NEXT_FIFO" "$_WT_RUN_DIR/next-$$.txt" "$_WT_PIDFILE" 2>/dev/null || true
}
add-zsh-hook zshexit _wt_zshexit

# 7. User convenience helpers
wt-vpn-allow() {
    case "${1:-status}" in
        on|1|true)
            export WT_ALLOW_VPN=1
            echo "[wt-suggest] Cloud suggestions allowed while on VPN in this shell (secret redaction stays active)."
            ;;
        off|0|false)
            unset WT_ALLOW_VPN
            echo "[wt-suggest] Cloud suggestions paused automatically whenever VPN is active (default)."
            ;;
        *)
            echo "WT_ALLOW_VPN=${WT_ALLOW_VPN:-0} (use: wt-vpn-allow on|off)"
            ;;
    esac
}

wt-toggle() {
    if [[ "$WT_SUGGEST_ENABLED" == "1" ]]; then
        export WT_SUGGEST_ENABLED=0
        _wt_cancel_debounce
        _WT_GHOST_NEXT=""
        _WT_GHOST_AI=""
        echo "[wt-suggest] Disabled in this shell."
    else
        export WT_SUGGEST_ENABLED=1
        echo "[wt-suggest] Enabled in this shell."
    fi
}
