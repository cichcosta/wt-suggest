-- integrations/wezterm/wt-suggest.lua
-- Non-blocking WezTerm bridge for wt-suggest (OSC 1337 user-var-changed -> pane:get_lines_as_text -> background Go binary)

local wezterm = require 'wezterm'

local M = {}

function M.setup(opts)
    opts = opts or {}
    local home_dir = os.getenv('HOME') or ''
    local bin = opts.binary or (home_dir .. '/.local/bin/wt-suggest')
    local lines = opts.lines or 60

    wezterm.on('user-var-changed', function(window, pane, name, value)
        if name ~= 'wt_done' or not value or #value == 0 then
            return
        end

        -- Payload format sent by Zsh precmd: "<zsh_pid>|<exit_code>|<seq>|<last_cmd>"
        local pid, exit_code, _seq, last_cmd = value:match('^(%d+)|(-?%d+)|(%d+)|(.*)$')
        if not pid then
            pid, exit_code, last_cmd = value:match('^(%d+)|(-?%d+)|(.*)$')
        end
        if not pid then
            return
        end

        local ok_text, screen = pcall(function()
            return pane:get_lines_as_text(lines)
        end)
        if not ok_text or not screen or #screen == 0 then
            return
        end

        local cwd = home_dir
        pcall(function()
            local uri = pane:get_current_working_dir()
            if uri and uri.file_path and #uri.file_path > 0 then
                cwd = uri.file_path
            end
        end)

        local run_dir = os.getenv('XDG_RUNTIME_DIR') or '/tmp'
        local ctx_file = string.format('%s/wt-suggest-ctx-%d-%s.txt', run_dir, pane:pane_id(), pid)
        local f = io.open(ctx_file, 'w')
        if not f then
            return
        end
        f:write(screen)
        f:close()

        wezterm.background_child_process({
            bin,
            'next',
            '--pid', pid,
            '--pane', tostring(pane:pane_id()),
            '--cwd', cwd,
            '--exit', exit_code,
            '--cmd', last_cmd or '',
            '--ctx', ctx_file,
        })
    end)
end

return M
