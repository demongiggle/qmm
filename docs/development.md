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

## Demo GIF

`make demo` (or `./scripts/record-demo.sh`) regenerates `assets/demo.gif`:
it builds qmm, drives a real client in tmux through the README choreography
(splits, pane-number jump, zoom, drop-down panel, second window, close-pane
confirmation, detach/reattach), snapshots the pane every ~200ms, and renders
the snapshots with `scripts/render-demo.py`. Requires `tmux`, `bash`, `htop`,
`python3` with Pillow, and `ffmpeg`. Set `KEEP_DEMO_FRAMES=1` to keep the raw
snapshots for debugging, and `DEMO_OUT=/path.gif` to write elsewhere.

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
- [ ] ``Ctrl-a ` `` opens the drop-down panel (top drawer, 30% height with side margins): type `date` in it, hide it with ``Ctrl-a ` ``, `Ctrl-a c` to another window, reopen — same shell, cwd, and scrollback; while open, typing, paste, and clicks never reach the panes underneath, and exiting its shell hides it so the next toggle spawns a fresh one
- [ ] click the pinned-right `[+]` in the status bar: a new window opens and takes focus (the button is hidden on very narrow terminals)
- [ ] click the pinned-right `[⧉]` button just left of `[+]` in the status bar: the active pane splits (stacked top/bottom unless at least twice as wide as tall, else side-by-side) and the new pane takes focus
- [ ] click a pane to focus it; click a window name in the status bar to switch windows
- [ ] drag a status-bar tab: an insertion marker appears only on that client, the drop reorders the tabs, and a plain click still switches windows
- [ ] drag a border: the pane resizes live and stays after detach/reattach
- [ ] right-drag a pane onto another window's tab: the pane moves on release, and left-dragging across the same tab selects text
- [ ] `Ctrl-a c` opens and focuses a window; `Ctrl-a n` / `p` switch; status bar updates
- [ ] `Ctrl-a Shift+Left/Right` moves the active window and stops at the first/last tab; `0-9`, `n` / `p`, and `l` follow the new dense numbering
- [ ] type in a pane, `Ctrl-a d` detaches, `qmm attach` restores with the pane intact
- [ ] reflow: run `seq 1 200` in a narrow pane, then widen the terminal (or drag a divider): wrapped lines rewrap wider instead of truncating, scrollback in `Ctrl-a [` shows the same text joined correctly, and shrinking back restores the original wrapping
- [ ] `Ctrl-a ?` opens the categorized help menu; wide terminals show two full-width columns, narrow
  terminals wrap and scroll, and `Esc` / `q` closes it; pane input resumes
- [ ] `Ctrl-a [` shows scrollback after `seq 1 50`; `h/j/k/l`, `w/b`, `gg/G`, `Ctrl-u/Ctrl-d`, and `/search` move the cursor
- [ ] `v` / `V` / `Ctrl-v` highlight a selection; `y` copies it, `q` quits without copying
- [ ] after `y`, the host paste shortcut pastes the text in another app (OSC 52); `Ctrl-a ]` types it back into the pane
- [ ] host paste: paste multi-line text with CRLF endings into `cat` — exactly the pasted lines arrive, no doubled blank lines; paste into a bracketed-paste shell or editor and it arrives as one insertion instead of executing line by line; pasting while help/settings/copy mode is open does nothing
- [ ] wide glyphs: `echo '你好世界 test'` — each glyph takes two cells, the following text stays aligned, and copying the line copies each glyph once; resize the pane and the wide pairs stay intact
- [ ] wheel-up enters copy mode from a live pane; wheel-down at the bottom closes it
- [ ] copy mode on one attached client does not cover the other client's screen
- [ ] `Ctrl-a s` opens categorized settings; arrows scroll, `←` / `→` changes a value, and `r` / `Ctrl-r` reloads the config
- [ ] settings page shows **Cursor shape** and **Cursor blink**; Block / Underline / Bar and blink On / Off change the host terminal's native cursor
- [ ] settings changes survive a server restart; external TOML edits take effect after `r` / `Ctrl-r` and update all attached clients
- [ ] a broken config file produces a timestamped `.bak`, a fresh default, a first-client warning dialog, and a `server.log` entry
- [ ] busy-pane close: run `sleep 60` (or `htop`), then `Ctrl-a x` opens the CLOSE PANE modal naming the foreground process; `n` / `Esc` cancels and the pane lives, `y` closes it; an idle shell pane (`Ctrl-a x`) closes immediately with no prompt
- [ ] enhanced keys: in an app that requests them (e.g. a recent `vim`/`nvim` enabling Kitty or `modifyOtherKeys` modes), modified chords such as `Ctrl-Enter` or `Ctrl-Shift-←` reach the app instead of collapsing to the plain key, while a plain legacy app still receives classic escapes (arrow keys show as `^[[A` etc. under `cat -v`)
- [ ] `Ctrl-a &` opens shutdown confirmation; `n` / `Esc` cancels; `y` ends the server
- [ ] `Ctrl-a Ctrl+Left/Right/Up/Down` resizes; holding Ctrl and repeating the arrow resizes without another prefix
- [ ] kill an idle pane (`Ctrl-a x`): window closes; killing the last pane quits everything
- [ ] `qmm kill-server` from another terminal shuts the session down
- [ ] two attached clients: the smaller terminal wins (min-size); closing it grows the other to full size
- [ ] tiny terminal (`<40x10`): shows "terminal too small" instead of garbage
- [ ] `QMM_DEBUG_LOG=/tmp/qmm.debug ./qmm` logs key/mouse events for troubleshooting

Mouse events can be injected without a real mouse (SGR 1006): press at
(col,row) is `ESC [ < 0 ; COL ; ROW M`, release is `... m`, and motion with
the button held is `... 32 ; COL ; ROW M` (coordinates are 1-based).
For the right button, use `2` for press and release and `34` for motion.
