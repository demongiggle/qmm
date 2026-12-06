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
