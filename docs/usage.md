# Usage

Prefix is `Ctrl-a`: press and release it, then press the next key.

## Headless sessions

You can start a shell, split its window, send input and read the terminal
from a script. No client has to be attached. Start with an unused session
name and a daemon launched by a version of qmm that supports these commands.

### 1. Start a session in the current directory

```sh
qmm new -d work 'pwd'
qmm ls
qmm capture-pane -t work
```

`new -d` prints the session name. Omit `'pwd'` for an idle shell, or use
`qmm new -d` to get an automatically chosen name. The optional command runs
in the first interactive shell, which stays available after the command
finishes. Input is asynchronous. If the directory hasn't appeared yet,
repeat the capture.

### 2. Build a three-pane window

```sh
qmm split -t work -h
qmm split -t work:0.1 -v
```

The first split creates a pane on the right. The second splits that pane
top to bottom. Each split focuses the new pane.

```text
Window 0
┌──────────┬──────────┐
│          │ work:0.1 │
│ work:0.0 ├──────────┤
│          │ work:0.2 │
└──────────┴──────────┘
```

| Target | Which pane receives the command? |
| --- | --- |
| `work` | Active pane of the active window |
| `work:0` | Active pane of window 0 |
| `work:0.1` | Pane 1 of window 0 |

Window numbers match the tabs. Pane numbers match `Ctrl-a q` and can
change when you rearrange the layout. Both start at zero.

### 3. Run a job and inspect it from another window

```sh
qmm send-keys -t work:0.1 'seq 100' Enter
qmm send-keys -t work:0.2 'sleep 300' Enter
qmm new-window -t work -n logs
qmm capture-pane -t work:0.1
qmm capture-pane -t work:0.1 -S -100
qmm send-keys -t work:0.2 C-c
```

The new window becomes active. The first capture prints the visible rows
of the upper-right pane. The second also includes up to 100 older rows,
so you can see the beginning of the sequence. `C-c` interrupts `sleep`
in the lower-right pane. Sending keys and capturing output leave focus on
`logs`. A successful send confirms input delivery. The command may still be running.

### 4. Attach and clean up

```sh
qmm attach work
```

Press `Ctrl-a 0` to see the three panes, then `Ctrl-a q` to check their
numbers. Detach with `Ctrl-a d`. When you're finished, run
`qmm kill-session work` from the original terminal to close all four shells.

### Headless command reference

| Command | Behavior |
| --- | --- |
| `qmm new -d [name [command]]` | Start detached and print the name. Quote the entire command as one argument. |
| `qmm split -t target [-h\|-v]` | Split left/right with `-h` or top/bottom with `-v` (default). |
| `qmm new-window -t target [-n name]` | Create and focus a window. `-n` pins its name. |
| `qmm send-keys -t target [-l] key ...` | Concatenate arguments without adding spaces. `-l` treats key names as text. |
| `qmm capture-pane -t target [-S row]` | Print plain text through the bottom of the screen. Row 0 is the first visible row. Negative rows reach into scrollback. |

`send-keys` recognizes `Enter`, `Tab`, `Space`, `Escape`, `BSpace`,
`Up`, `Down`, `Left`, `Right` and `C-a` through `C-z`. Other arguments
are text. Use `qmm send-keys -t work -l Enter` to type the word “Enter”.
Use `--` before text starting with a dash. Frozen windows allow capture
and reject `send-keys` and `split`.

## Panes and windows

| Keys | Action |
| :--- | :--- |
| `Ctrl-a` `\|` | Split left/right |
| `Ctrl-a` `-` | Split top/bottom |
| `Ctrl-a` `c` | New window |
| `Ctrl-a` `n` / `p` | Next / previous window |
| `Ctrl-a` `l` | Back to last window |
| `Ctrl-a` `Shift+←/→` | Move active window one slot (stops at either end) |
| `Ctrl-a` `0`–`9` | Switch to window number (two digits wait briefly) |
| `Ctrl-a` `o` | Cycle to next pane |
| `Ctrl-a` `q` | Show pane numbers / jump to pane |
| `Ctrl-a` `m` | Move active pane to another window (preview with `←`/`→`, `c` new, `Enter` confirm) |
| `Ctrl-a` `s` | Open categorized settings |
| `Ctrl-a` `S` | Sessions (switch / rename / new) |
| `Ctrl-a` `f` | Freeze or thaw the active window |
| `Ctrl-a` `L` | Saved layouts (restore / save / delete) |
| `Ctrl-a` `x` | Close current pane |
| `Ctrl-a` `&` | Shut down session (confirm) |
| `Ctrl-a` `R` | Restart session (confirm) |
| `Ctrl-a` `z` | Toggle floating pane zoom |
| `Ctrl-a` `` ` `` | Toggle global drop-down panel |
| `Ctrl-a` `[` | Enter scrollback / copy mode |
| `Ctrl-a` `]` | Paste the last copied text |
| `Ctrl-a` `=` | Choose from paste history |
| `Ctrl-a` `d` | Detach; the session keeps running |
| `Ctrl-a` `Ctrl+←/→/↑/↓` | Resize pane (repeatable) |
| `Ctrl-a` `Ctrl+a` | Send a literal `Ctrl-a` to the app |
| `Ctrl-a` `?` | Show categorized key help |

The split keys match the divider they draw: `|` separates left/right panes
and `-` separates top/bottom panes. New panes and windows take focus
immediately, so the next keystrokes go to the shell you just opened.

Press `Ctrl-a` `f` to freeze a window for every attached client. Output keeps
updating, and the split layout and zoom stay in place. A frozen tab shows
`[F]`. The active window displays **Frozen · Ctrl-A f to thaw**. Read-only and
non-mutating actions remain available while frozen: copy mode (`Ctrl-a` `[`),
mouse text selection and copy, mouse-wheel scrollback, switching or creating
windows, drop-down panel (`Ctrl-a` `` ` ``), settings (`Ctrl-a` `s`), saved
layouts (`Ctrl-a` `L`), sessions (`Ctrl-a` `S`), help (`Ctrl-a` `?`), and
detach (`Ctrl-a` `d`). Thaw the window to type, paste, change focus, or edit
its panes again. Freeze lasts for the live window's lifetime. A window created
from a saved layout starts editable.

`Ctrl-a` `&`, `Ctrl-a` `R`, and `Ctrl-a` `x` on the last pane while any
window is frozen are blocked and show a **FROZEN WINDOWS** dialog explaining
to thaw first (`Ctrl-a` `f` on the frozen window). Dismiss the dialog with
Esc, Enter or `q`; the operation does not run until frozen windows are
thawed manually.

Window tabs can be reordered by dragging them with the mouse or with
`Ctrl-a` `Shift+←/→`. A drop inserts the grabbed tab at the boundary under the
pointer, and qmm renumbers every window densely `0..N-1` to match the new
order; the active window and `Ctrl-a` `l` last-window pointer follow their
windows. Numeric jumps use the new numbers. A plain tab click switches windows
when released, while dragging an inactive tab does not select it. The order
lives in the running session, so detach/reattach and `qmm restart` preserve it;
only starting a fresh session resets the order to creation order. Some
terminals consume Shift-arrow chords themselves; configure the host terminal to
pass them through if `Ctrl-a` `Shift+←/→` does nothing.

### Drop-down panel

Press ``Ctrl-a` `` ` `` to toggle a global drop-down terminal panel anchored at
the top of the screen. The panel covers the panes, dividers, and any floating
zoom beneath it, occupying **30%** of the content height with a **10%** side
margin on the left and right by default. Both values can be adjusted live under
**Drop-down panel** in `Ctrl-a` `s` (`height` and `side_margin` under
`[dropdown]` in `config.toml`).

The drop-down shell is shared across all windows in the session: hiding it and
switching windows keeps its running command, working directory, output, and
scrollback intact. Visibility is session-wide across attached clients.

While the drop-down panel is open, it owns keyboard and mouse focus so drags,
splits, and layout-editing commands cannot disturb the panes underneath.
Switching windows — via keyboard (`Ctrl-a` `n`, `p`, `l`, or `0`–`9`) or by
clicking a window tab in the status bar — and switching panes — via `Ctrl-a` `o`
or by clicking an exposed pane outside the drop-down panel — remain available
and automatically hide the drop-down panel (keeping its shell running in the
background). Panel-scoped commands (`Ctrl-a` `` ` ``, `Ctrl-a` `Ctrl+a`,
`Ctrl-a` `[`, `Ctrl-a` `]`, `Ctrl-a` `=`, mouse text selection, and wheel
scrolling inside the panel) and session basics (`Ctrl-a` `s`, `Ctrl-a` `?`,
`Ctrl-a` `d`, `Ctrl-a` `&`, `Ctrl-a` `R`) remain available.

Exiting the shell inside the drop-down panel simply closes and hides the panel;
the next toggle spawns a fresh shell. When leaving qmm (by exiting the last
regular pane, `Ctrl-a` `&`, or `qmm kill-server`), qmm ignores whatever is
running in the drop-down panel and tears it down without prompting.

### Renaming a session

Run `qmm rename-session default work` or `qmm rename-session work default`.
Both arguments are required. In `Ctrl-a S`, highlight the current or another
session, press `e`, edit the prefilled name and press Enter. Esc or Ctrl-c
cancels editing. The menu stays on the renamed row without switching sessions;
`r`, `R` and Ctrl-r refresh, and `n` creates a session.

Names use 1–64 ASCII letters, digits, dots, underscores or hyphens. They cannot
start with `.` or `-`, or end in `.lock`, `.pid`, `.log` or `.restart.toml`.
An unchanged name succeeds for a live session. Occupied names are refused.
After a rename, `qmm ls` shows only the new identity, `qmm attach work` uses
it, and the old name can be reused immediately. No panes or clients restart.
Existing processes retain their launch-time `QMM_SESSION`; newly created panes
inherit the current name. `QMM_DAEMON_PID` identifies the same daemon across
renames for nested attach and restart checks.

Updating the binary alone does not enable rename on older running daemons.
Start the session with a rename-capable qmm first. If an older attached client
cannot restart after a rename, reattach to the new name with an updated qmm.

### Restarting a session

Press `Ctrl-a` `R` to restart the current session. qmm always asks for
confirmation (`y`/Enter restarts, `n`/Esc cancels); there is no settings
toggle for restart. From another terminal, run `qmm restart [name]`; with no
name it picks the default or sole running session just like `qmm attach`.
`qmm restart` refuses to run from a pane of the session it is targeting,
because terminating that server would kill the command before it can relaunch
the session — run it from a different terminal or another session.

A restart kills the old session daemon and relaunches it from the on-disk qmm
executable, so a binary installed by `qmm update` takes effect. Before the old
daemon exits it temporarily saves every window in status-bar order:

- Window names (including pinned layout names), split trees and ratios, active
  window, active pane, and floating zoom state.
- Each pane's working directory and, for a busy pane, the foreground process
  argv. The foreground process is killed and re-executed fresh through the
  pane's login shell; idle shells reopen in their saved working directory.
  Shell history, pipelines, redirections, and hand-made environment changes are
  not captured or replayed.

Not restored: frozen flags (thaw frozen windows before restarting — frozen
windows block restart just as they block shutdown), the drop-down panel,
scrollback, paste history, and the last-window pointer.

The temporary snapshot lives beside the session socket as
`<socket>.restart.toml` (mode `0600`, atomic replace), is consumed once by the
next server start, and is never written into `layouts.toml`. A malformed or
newer-version snapshot is logged to the session's server log (`server.log` for
`default`, `<socket>.log` for named sessions), discarded, and the session
starts with a normal initial window.

The terminal or in-app client that initiated the restart reattaches to the
relaunched session automatically. Other attached clients receive a clean
"session restarting" goodbye and exit. `qmm update` does not restart sessions
on its own; run `qmm restart` when convenient. Sessions started by older qmm
builds that lack restart support need one manual `qmm kill-server` followed by
`qmm` before `qmm restart` can manage them.

### Fast, precise pane movement

`Ctrl-a` `q` is tmux-style `display-panes`: a large, color-coded number
appears in every pane and the status bar hints at the range. Press a number to
focus that pane; `Esc`, `q`, `Ctrl-c`, or any other non-number key cancels.
The overlay belongs only to the attached client and clears after about two
seconds. Numbers start at zero and follow the top edge of each pane from
top to bottom. Panes that start on the same row are numbered left to right.

With more than ten panes, a first digit that could begin a two-digit number
waits briefly: type the next digit, press Enter to accept the first digit, or
wait for automatic selection. Jumping to a hidden pane while zoomed restores
the split layout.

Ctrl-arrow resize keys are repeatable: after `Ctrl-a` `Ctrl+→`, keep Ctrl held
and press another arrow within half a second to resize again without another
prefix. A different Ctrl-arrow works in the same repeat window; any other
key, a new prefix, or the timeout ends it and returns Ctrl-arrow input to
the pane.

Keys that are not qmm chords reach the focused app in the dialect that app
negotiated: the client sends structured key events (key plus modifiers) and
the server re-encodes each one for the pane's modes — application cursor
keys, xterm `modifyOtherKeys`, or the Kitty keyboard protocol (CSI-u) —
falling back to legacy byte sequences for apps that asked for none of them.
Modified chords such as `Ctrl-Shift-←` or `Ctrl-Enter` therefore reach apps
that opted in instead of collapsing to the plain key; qmm's own chords
(prefix keys, the copy key) are still intercepted before encoding.

## Help and settings, right where you work

`Ctrl-a` `?` opens a categorized, color-coded cheatsheet for pane, window,
layout, session, and mouse commands. Modifier names are spelled out for
arrow chords and `Ctrl+a`; uppercase `S` and `L` remain the sessions and
saved-layout keys. Settings, sessions, and saved-layout menus keep the
original 78×22 cap, while help uses a content-sized panel: large enough for
two complete columns on wide terminals, with extra rows for wrapping, but
still centered with margins. Help shows two columns only when every complete
key and description fits on one line; on shorter or narrower terminals it
uses one scrollable column and wraps long descriptions. Scroll with `↑` /
`↓`, `PgUp` / `PgDn`, or `j` / `k`; press `Esc`, `q`, or almost any other
key to close it. The menu is local to the attached client.

`Ctrl-a` `s` opens a categorized, scrollable settings page. Use `↑` / `↓`
(or `j` / `k`), `PgUp` / `PgDn`, `Home` / `End`, or `g` / `G` to move; press
`←` / `→` (or `h` / `l`), Enter, Space, or Tab to cycle a value. Press `r` or
`Ctrl-r` to reload external config edits, or `q`, `Esc`, `Ctrl-c`, `s`, or
`Ctrl-a` `s` to close.

Settings include the theme, status clock, cursor shape (`Block`, `Underline`, or
`Bar`), cursor blink, pane-number timeout, double-click zoom, close-pane
confirmation, keyboard resize step, automatic window names, shutdown
confirmation, the copy-selection key, and drop-down panel height and side
margin.

**Theme** selects one of the built-in palettes or **Default (terminal)**. A
named theme colors every piece of qmm chrome — status and copy bars, borders,
help, settings, dialogs, pane numbers, text selection, and the copy cursor —
and applies a full 256-color ANSI table to pane output. Entries 0–15
come from the theme's semantic colors; the standard 16–231 color cube and the
232–255 grayscale ramp are tinted toward the theme background, accent, and
text. qmm reports the named palette to applications that query the terminal
and adjusts themed text when an indexed background makes it hard to read.
Explicit RGB colors are preserved. The default theme preserves the classic qmm
colors and does not change pane output. Themes are saved as
`theme` under `[appearance]` in `config.toml`.

The selected theme sets the status bar colors and uses its accent for the
active pane border and active window tab. Copy mode, pane movement, and pane
numbering use a distinct status bar background from the same theme. qmm ignores
legacy `status_bar_color`, `active_pane_border`, and `status_line_color` entries
and drops them when it next saves settings.

The default caret is a steady block. Turn **Cursor blink** on for the 500 ms
blink cycle. **Cursor shape** uses the host terminal's native DECSCUSR caret — steady block, underline, or bar — so the
underlying pane text stays visible. qmm toggles that caret's visibility for
blinking, keeping its rate independent of pane output and frame rate.
Applications still control cursor visibility; their own DECSCUSR style requests
are ignored. Terminals without DECSCUSR fall back to their default cursor shape.

The built-in themes mirror qcode's catalog:

| Theme family | Dark ID | Light ID |
| --- | --- | --- |
| Catppuccin | `catppuccin-mocha` | `catppuccin-latte` |
| Dracula | `dracula` | `alucard` |
| Gruvbox | `gruvbox-dark` | `gruvbox-light` |
| Solarized | `solarized-dark` | `solarized-light` |
| Nord | `nord-dark` | `nord-light` |
| Tokyo Night | `tokyo-night` | `tokyo-night-day` |
| One | `one-dark` | `one-light` |
| Rosé Pine | `rose-pine` | `rose-pine-dawn` |
| Everforest | `everforest-dark` | `everforest-light` |
| Kanagawa | `kanagawa-wave` | `kanagawa-lotus` |
| Ayu | `ayu-dark` | `ayu-light` |
| Flexoki | `flexoki-dark` | `flexoki-light` |
| Night Owl | `night-owl` | `light-owl` |
| Monokai | `monokai` | — |
| GitHub | `github-dark` | `github-light` |

See [configuration](configuration.md) for where settings live and how
external edits, backups, and warnings work.

## Saved layouts

`Ctrl-a` `L` opens the saved-layout menu for the attached client. A
layout is a reusable template for one window: its split tree plus each pane's
foreground command line and working directory at save time.

- `s`, or Enter on **+ Save current window**, prompts for a name. Names use
  letters, digits, `.`, `_`, and `-` (up to 32 characters). Enter with an empty
  name picks `layout-N`. Saving over an existing name asks for `y/n`
  confirmation.
- Enter on a saved layout restores it into a new window and makes that window
  active; the current window is untouched. The new window is named after the
  layout and keeps that name instead of automatic process renaming.
- `d` deletes the selected saved layout after `y/n` confirmation.
- `q`, `Esc`, `Ctrl-c`, or `Ctrl-a` `L` closes the menu; on short
  terminals the list scrolls like help and settings.

Each restored pane opens the usual interactive login shell (`$SHELL -l`) in
its saved working directory. qmm submits the saved command and arguments as a
foreground job. Shell startup files apply just as they do in a new pane. When
the command finishes, fails, or is interrupted with `Ctrl-c`, its output stays
in the pane and the shell accepts the next command. Type `exit` at the prompt
or press `Ctrl-a` `x` to close the pane.

Layouts capture the running program's arguments. Shell history, pipelines,
redirections, and environment changes made by hand in the original shell are
outside that snapshot.

Layouts persist in `layouts.toml` in the same directory as `config.toml`
(including when `QMM_CONFIG` points elsewhere) with `0600` permissions and
atomic writes. The menu reloads the file when it opens. A malformed file is
backed up as `layouts.toml.<timestamp>.bak`; a file written by a newer qmm is
reported and left untouched. Because the file stores command arguments, treat
it like shell history.

## Scrollback and vim-style copy mode

`Ctrl-a` `[` opens copy mode inside the active pane: a view of that pane's
scrollback (up to 2,000 lines per pane at the current width) plus its current
screen, drawn in the pane's own rectangle. The view opens on the pane's
cursor — the line you were typing at — with the bottom of the buffer in
view, so the live screen maps onto the pane exactly as you left it. The
other panes and dividers stay visible and live, and the view follows the
pane when the layout changes. Instead of
stacking a second status line under the pane, the copy status line takes over
the bottom status-bar row in its own color, so the pane keeps every row for
scrollback. Movement is vim-style, and the view belongs only to the attached
client that opened it — other clients keep using the pane as usual. Copy mode
is modal for the keyboard: keys drive the view, and `Esc`, `q`, or `Ctrl-c`
(with no selection) leave it. Copy the selection with the configured copy key
(`Ctrl-Y` by default; see settings above), or with `y` or `Enter`;
`Ctrl-c` copies while a `v`/`V`/`Ctrl-v` selection is active.

Copy mode is per-pane and per-client: switching to another pane or window,
opening menus or overlays (help, settings, sessions, layouts, paste history,
drop-down, or dialogs), zooming, resizing, or splitting leaves each pane's
copy view, scroll position, selection, and search intact. While focused on
another pane, the paused pane hides its copy cursor and shows a subtle
`[copy]` indicator in its top-left corner, and your keyboard controls the
newly focused pane normally. Switching back resumes copy mode right where
you left off. All `Ctrl-a` prefix chords remain available while a copy-mode
pane is focused, and copy mode closes only when you close or copy from that
pane while it is focused (or when the pane itself exits). A drag that starts
inside a copy view stays clamped to its edges; dragging in another live pane
starts an ordinary mouse selection there without disturbing existing copy
modes.

Dragging over text with the mouse selects it without entering copy mode; see
[Mouse shortcuts](#mouse-shortcuts). The selection highlight stays visible
until you copy it or click elsewhere.

| Key | Action |
| :--- | :--- |
| `h` / `j` / `k` / `l`, arrows | Move by character / line |
| `w` / `b` / `e` | Next word / previous word / word end |
| `0` / `^` / `$` | Line start / first non-blank / line end |
| `g` `g`, `G` | First line / last line (`15G` jumps to line 15) |
| `H` / `M` / `L` | Top / middle / bottom of the visible page |
| `Ctrl-u` / `Ctrl-d`, `Ctrl-b` / `Ctrl-f`, `PgUp` / `PgDn` | Half / full page |
| `/` / `?`, `n` / `N` | Search forward / backward, repeat / reverse |
| `v` / `V` / `Ctrl-v` | Character / line / rectangle selection |
| `Ctrl-Y` (configurable) | Copy the selection and leave copy mode |
| `y`, Enter, `Ctrl-c` with selection | Copy the selection and leave copy mode |
| `q`, `Esc`, `Ctrl-c` with no selection | Leave copy mode without copying |

The **Copy mode** settings section offers `Ctrl-Y` (default),
`Ctrl-Shift-X`, `Ctrl-Shift-C`, and `Ctrl-Insert`. The corresponding
`copy_key` IDs under `[copy]` in `config.toml` are `ctrl-y`,
`ctrl-shift-x`, `ctrl-shift-c`, and `ctrl-insert`. The default is a single
control byte (`^Y`) that every terminal forwards untouched, whereas
modified-letter chords are regularly claimed by the host terminal for its own
clipboard — or collapsed to the unmodified key — long before qmm's pty sees
them. If copies seem to do nothing, use `y`, `Enter`, or `Ctrl-c` with an
active keyboard selection, or pick another key — a mouse selection copies with
the configured key only, since every other key belongs to the pane. The
[terminal copy-key investigation](investigations/terminal-copy-keys-2026.md)
has the details and the per-terminal workarounds.

Motions accept a numeric prefix (`10j`, `3w`), and the view follows the
cursor. `y` with no active selection copies the current line. Copied text goes
to the host terminal's clipboard through an OSC 52 escape sequence (supported
by xterm, iTerm2, WezTerm, kitty, and others). qmm also keeps the 20 most
recent distinct copies in session memory, up to 64 KiB each, shared by all
attached clients. Copying the same text again moves it to the top.

Use `Ctrl-a` `]` to paste the latest copy into the active pane, even if the
terminal ignores OSC 52. To paste an older copy, press `Ctrl-a` `=`, move with
`j`/`k` or the arrow keys, and press `Enter`. Press `Esc` or `q` to cancel.
The picker shows line breaks as ↵ and pastes the original text. Pasting an
older entry keeps the latest copy ready on `Ctrl-a` `]`.

Pasting from the host terminal (its own paste shortcut, e.g. `Ctrl-Shift-V`)
also lands in the active pane, delivered as one paste rather than typed key
by key. Line endings are normalized on the way in: CRLF and standalone LF
both become a single CR, so a Windows clipboard never yields doubled blank
lines. When the app in the pane has enabled bracketed paste (DEC mode 2004 —
most shells and editors do), qmm wraps the paste in the
`ESC[200~`/`ESC[201~` markers, including `Ctrl-a` `]` and `Ctrl-a` `=` pastes,
and strips any markers embedded in the pasted text so it cannot break out of
the envelope. A paste that arrives while a modal overlay owns the keyboard
(help, settings, a menu, copy mode, a confirmation) is swallowed rather than
leaking into the pane underneath, and pastes into a frozen window are dropped.

Scrollback is line-oriented: ordinary shell output is captured as it scrolls
off the top, while alternate-screen applications (vim, less, top) are not
added to the history. When a pane changes width — terminal resize, divider
drag, detach and reattach at a different size, or a smaller second client
attaching — the main screen and its scrollback **reflow**: soft-wrapped lines
join up and rewrap at the new width instead of truncating, the cursor follows
its text, and growing back to the old width restores the original wrapping.
The alternate screen does not reflow; it is cropped or padded and the app
redraws itself at the new size. Double-width glyphs (CJK and other full-width
runes) occupy two terminal cells in the live screen, scrollback, selection,
and copying, and stay intact across edits and resizes. The mouse wheel
scrolls copy mode; wheel-up enters it from a live pane and wheel-down at the
bottom closes it.

### Mouse shortcuts

Click a pane to focus it; double-click a pane to float it above the split as a
centered zoom overlay, or double-click the floating pane to restore the
layout. Click a window name in the status bar to switch windows, or click the
pinned-right `[+]` to open a new window, or the `[⧉]` button just left of it
to split the active pane (stacked top/bottom unless the pane is at least
twice as wide as it is tall, in which case it splits left/right); the new
pane takes focus, same as `Ctrl-a -` / `Ctrl-a |`. Drag a
border between panes to resize live, or drag a status-bar tab to reorder
windows (only the dragging client sees the insertion marker, and the new order
commits on release). Right-drag a pane onto another pane in the same unzoomed
window to preview a swap, or onto another window's tab to preview a move.
Release over the target to commit. The dragged pane gets focus. Release on
the source pane or a divider to cancel. Use `Ctrl-a` `m` if your terminal intercepts
right-button input. Scrolling the wheel enters copy mode and moves through the
active pane's scrollback (see above).
The wheel also scrolls help, settings, sessions, saved layouts, and paste
history while those menus are open. A wheel event dismisses the transient
pane numbers. During copy mode, clicking another pane, starting a mouse
selection in another live pane, or dragging a divider preserves the original
pane's copy view.

Left-drag across text in a pane to select it. The moment the pointer leaves the
cell it started in, qmm draws a character-wise selection over a frozen
snapshot of that pane, so the highlight stays put while output keeps arriving.
The selection is not a mode: it never takes the keyboard and never blocks other
actions. Press the configured copy key — `Ctrl-Y` by default — to copy
the selection to the host clipboard and qmm's paste history and return to the
live pane, where `Ctrl-a` `]` pastes it. `y`, `Enter`, `Esc`, and `Ctrl-c` are
ordinary keys here and go to the shell, just like everything else. Scrolling
the wheel with a selection active extends it into (or back out of) the
scrollback; wheel-down on the newest line ends it.

Because qmm asks the terminal for mouse events, a plain drag belongs to qmm and
the terminal makes no selection of its own. Most terminals let you hold
`Shift` while dragging to override that: the terminal then selects and copies
with its own chords, at the cost of covering only the visible screen (qmm runs
on the alternate screen) and of qmm ignoring that gesture entirely.

Any other input ends the selection and then does what it normally does: typing
returns to the shell, clicking another pane focuses it, clicking a status-bar
tab switches windows, double-clicking zooms, and prefix chords such as
`Ctrl-a` `[` or `Ctrl-a` `d` still work. Plain clicks (no drag) behave as
before: click to focus, double-click to zoom.

## Deliberate shutdown

`Ctrl-a` `x` closes an idle shell pane immediately. When a foreground process is
detected in the active pane and **Confirm close pane** is on (the default;
`confirm_close_pane` under `[panes]` in `config.toml`),
`Ctrl-a` `x` opens a local confirmation modal showing the detected foreground
process; background or suspended shell jobs are not inspected. Press `y` or
Enter to close the pane; `n`, `q`, `Esc`, or `Ctrl-c` cancels. If the active
pane is the last pane in the session and is idle (or **Confirm close pane** is
off), `Ctrl-a` `x` falls back to the `Ctrl-a` `&` shutdown flow.

Unless **Confirm shutdown** is off, the destructive `Ctrl-a` `&` chord opens a
modal confirmation before ending qmm's single session. Press `y` or Enter
to shut down every window and pane; `n`, `q`, `Esc`, or `Ctrl-c` cancels.
Other keys are swallowed while the dialog is open. The dialog is local to the
attached client; `qmm kill-server` shuts down immediately without a prompt.

When the shell in the last pane of the last window exits, the session ends and
attached clients exit with it. This shell-driven exit is not prompted.
