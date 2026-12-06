# Development

```sh
make check         # format check, vet, build, and tests
make release       # build qmm_<os>_<arch> release assets in dist/
go test ./...      # unit + integration tests
go vet ./...
go build -o qmm ./cmd/qmm
```

`make build` stamps the current Git tag into `qmm --version` (or `dev` for
untagged commits); set `VERSION=vX.Y.Z` to override it. `make release`
cross-compiles the Linux, macOS, and FreeBSD binaries that `qmm update`
expects, using the same version value. Upload those `dist/qmm_*` files to the
GitHub release for that tag.

See the [server architecture map](architecture.md) for entry points, state
owners, and tests per flow.

## Manual smoke checklist

Automated coverage lives in `go test ./...`; integration tests drive a real
server over a Unix socket. The interactive path is best checked by hand or
under `script(1)`:

```sh
QMM_SOCKET_DIR=$(mktemp -d) script -qec ./qmm /tmp/qmm.log
```

- [ ] `qmm` starts a session: shell appears, status bar shows `0:<name>*` plus clock
- [ ] `printf '\033[31mred\033[0m \033[48;5;22mgreen\033[0m\n'` shows colors in a pane
- [ ] choose a theme in `Ctrl-a s`; chrome and 256-color pane output recolor, `Default (terminal)` restores the classic colors
- [ ] active pane border, active window tab, and `Ctrl-a ?` help are color-coded
- [ ] `Ctrl-a |` splits left/right; `Ctrl-a -` splits top/bottom; the new pane takes focus
- [ ] `Ctrl-a o` cycles panes; focus follows
- [ ] `Ctrl-a q` numbers every pane; `0` / `1` jumps there and clears the overlay
- [ ] `Ctrl-a z` floats the active pane (centered, at least 2% margins, `Z` flag), toggle restores
- [ ] double-click a pane zooms it; double-click the floating pane restores the split
- [ ] click a pane to focus it; click a window name in the status bar to switch windows
- [ ] drag a status-bar tab: an insertion marker appears only on that client, the drop reorders the tabs, and a plain click still switches windows
- [ ] drag a border: the pane resizes live and stays after detach/reattach
- [ ] right-drag a pane onto another window's tab: the pane moves on release, and left-dragging across the same tab selects text
- [ ] `Ctrl-a c` opens and focuses a window; `Ctrl-a n` / `p` switch; status bar updates
- [ ] `Ctrl-a Shift+Left/Right` moves the active window and stops at the first/last tab; `0-9`, `n` / `p`, and `l` follow the new dense numbering
- [ ] type in a pane, `Ctrl-a d` detaches, `qmm attach` restores with the pane intact
- [ ] `Ctrl-a ?` opens the categorized help menu; wide terminals show two full-width columns, narrow
  terminals wrap and scroll, and `Esc` / `q` closes it; pane input resumes
- [ ] `Ctrl-a [` shows scrollback after `seq 1 50`; `h/j/k/l`, `w/b`, `gg/G`, `Ctrl-u/Ctrl-d`, and `/search` move the cursor
- [ ] `v` / `V` / `Ctrl-v` highlight a selection; `y` copies it, `q` quits without copying
- [ ] after `y`, the host paste shortcut pastes the text in another app (OSC 52); `Ctrl-a ]` types it back into the pane
- [ ] wheel-up enters copy mode from a live pane; wheel-down at the bottom closes it
- [ ] copy mode on one attached client does not cover the other client's screen
- [ ] `Ctrl-a s` opens categorized settings; arrows scroll, `←` / `→` changes a value, and `r` / `Ctrl-r` reloads the config
- [ ] settings page shows **Cursor shape** and **Cursor blink**; Block / Underline / Bar and blink On / Off change the host terminal's native cursor
- [ ] settings changes survive a server restart; external TOML edits take effect after `r` / `Ctrl-r` and update all attached clients
- [ ] a broken config file produces a timestamped `.bak`, a fresh default, a first-client warning dialog, and a `server.log` entry
- [ ] `Ctrl-a &` opens shutdown confirmation; `n` / `Esc` cancels; `y` ends the server
- [ ] `Ctrl-a Ctrl+Left/Right/Up/Down` resizes; holding Ctrl and repeating the arrow resizes without another prefix
- [ ] kill the pane (`Ctrl-a x`): window closes; killing the last pane quits everything
- [ ] `qmm kill-server` from another terminal shuts the session down
- [ ] two attached clients: the smaller terminal wins (min-size); closing it grows the other to full size
- [ ] tiny terminal (`<40x10`): shows "terminal too small" instead of garbage
- [ ] `QMM_DEBUG_LOG=/tmp/qmm.debug ./qmm` logs key/mouse events for troubleshooting

Mouse events can be injected without a real mouse (SGR 1006): press at
(col,row) is `ESC [ < 0 ; COL ; ROW M`, release is `... m`, and motion with
the button held is `... 32 ; COL ; ROW M` (coordinates are 1-based).
For the right button, use `2` for press and release and `34` for motion.
