# Configuration

Values are shared by all attached clients for the server's lifetime and are
saved automatically to `$XDG_CONFIG_HOME/qmm/config.toml` (or
`~/.config/qmm/config.toml`). `QMM_CONFIG` overrides the full file path.
The first server start creates the file with defaults. Saves write stable
setting IDs, and qmm still reads the legacy values written by earlier releases.
Missing keys use defaults. Unknown keys and invalid values produce warnings
while valid settings still load. A successful `r` / `Ctrl-r` reload applies
external edits to every client and closes the settings page. If the file is
malformed, qmm backs it up as `config.toml.<timestamp>.bak` and writes fresh
defaults. Startup warnings appear once on the first attached client and are
logged in `server.log`.

The file a first start writes today:

```toml
[appearance]
  theme = "default"
  status_bar_clock = "on"
  cursor_shape = "block"
  cursor_blink = "off"

[panes]
  pane_number_timeout = "2s"
  double_click_zoom = "on"
  confirm_close_pane = "on"

[layout]
  keyboard_resize_step = "2"
  automatic_window_names = "on"

[session]
  confirm_shutdown = "on"

[copy]
  copy_key = "ctrl-y"

[dropdown]
  height = "30%"
  side_margin = "10%"
```

Every value is a string. qmm writes the canonical IDs shown and still accepts
the legacy labels older releases wrote (`On`/`Off`, `Ctrl-Y`, `4 cells`, …)
for non-theme settings. Change values in `Ctrl-a s` and qmm saves the file for
you, or edit it by hand and press `r` / `Ctrl-r` in settings to apply the
edits live. The drop-down height accepts `20%`–`70%` and its side margin
`0%`–`25%`; `keyboard_resize_step` accepts `1`, `2`, or `4` cells, and
`pane_number_timeout` accepts `2s`, `1s`, or `5s`.

Layouts persist in `layouts.toml` in the same directory as `config.toml`
(including when `QMM_CONFIG` points elsewhere) with `0600` permissions and
atomic writes. See [usage](usage.md#saved-layouts).

## Sockets, logs, environment

```text
qmm (client)  ──gob over unix socket──▶  qmm server (detached daemon)
   tcell UI                                  owns PTYs, vt10x terminals,
   input + mouse                             layout tree, compositor
```

The server socket lives in `$QMM_SOCKET_DIR/default`,
`$XDG_RUNTIME_DIR/qmm-<uid>/default`, or
`/tmp/qmm-<uid>/default`. qmm creates its socket directory with mode `0700`.
An existing directory must belong to your user and grant no group or other
permissions. qmm rejects symlinks at the socket directory path. When overriding
the location, choose a parent where other users cannot replace your directory.
During a restart, a temporary `<session>.restart.toml` snapshot is written
beside the socket with mode `0600` and consumed on the next server start.
Server logs are written to `server.log` next to the socket.
Settings live in `$XDG_CONFIG_HOME/qmm/config.toml` or
`~/.config/qmm/config.toml`; `QMM_CONFIG` replaces that path with a full
file path. Environment variables:

- `QMM_SOCKET_DIR` — override the socket directory, useful for testing
- `QMM_CONFIG` — override the full config file path, useful for testing
- `QMM_DEBUG_LOG` — append client-side input events to this file
- `QMM_ALLOW_NESTED` — allow attaching to the session this terminal is a pane
  of. qmm refuses that by default: panes export `QMM_SESSION`, and a client
  started from a pane that attached back to its own session would nest qmm
  inside itself, shrinking the session by one row per resize round until it
  collapses to "terminal too small". The guard reads the inherited environment,
  so it works the same in any pane shell; launchers that scrub it (`sudo`,
  `ssh` without `SendEnv`, `env -i`) bypass the guard.

See the [server architecture map](architecture.md) for entry points, state
owners, and tests.
