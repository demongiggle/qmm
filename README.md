<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/qmm-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="assets/qmm-light.png" />
    <img src="assets/qmm-light.png" alt="qmm logo" width="720" />
  </picture>
</p>

<p align="center">
  <strong>One terminal. Every process. Pick up exactly where you left off.</strong>
</p>

<p align="center">
  <a href="https://github.com/demongiggle/qmm/actions/workflows/ci.yml"><img src="https://github.com/demongiggle/qmm/actions/workflows/ci.yml/badge.svg" alt="ci" /></a>
  <a href="https://github.com/demongiggle/qmm/releases/latest"><img src="https://img.shields.io/github/v/release/demongiggle/qmm" alt="latest release" /></a>
  <a href="https://go.dev"><img src="https://img.shields.io/github/go-mod/go-version/demongiggle/qmm" alt="go version" /></a>
</p>

<p align="center">
  <a href="https://ko-fi.com/X0I82CKO6K"><img src="https://img.shields.io/badge/Ko--fi-Non--Taiwan-3977B8?style=flat&amp;logo=kofi&amp;logoColor=white" alt="Ko-fi" /></a>
  <a href="https://portaly.cc/wowgigo/support"><img src="https://img.shields.io/badge/%E2%99%A5%20Portaly-Taiwan-14B8A6?style=flat" alt="Portaly" /></a>
</p>

**qmm** is a tmux-like terminal multiplexer for Linux, written in Go.
One terminal becomes panes + windows, mouse or keyboard, detach and reattach
with everything intact. One binary, auto-managed config, help on demand.

[Demo](#demo) · [Highlights](#highlights) · [Quick start](#quick-start) ·
[Docs](#docs) · [Current scope](#current-scope)

## Demo

![qmm demo: multi-pane, multi-window, floating zoom, drop-down panel](assets/demo.gif)

30s, all live: `htop` left, colored log tail top-right, character rain bottom-right — `Ctrl-a q` + `2` jumps panes, `Ctrl-a z` zooms/restores, ``Ctrl-a ` `` drops the panel down, `Ctrl-a c` opens a second `htop` window (`Ctrl-a p` back), `Ctrl-a x` on `htop` shows the close-pane confirmation (cancelled), `Ctrl-a d` detaches and reattaches.

## Highlights ✨

* 📦 **One binary, zero setup** — install, run `qmm`, you're in.
* 🔌 **Session stays alive** — `Ctrl-a d` detaches, `qmm attach` restores.
* 🖱️ **Mouse + keyboard** — click focus, double-click zoom, drag dividers/tabs, right-drag to move panes, pinned `[+]` opens a window.
* 🔍 **Floating zoom** — `Ctrl-a z` centers the pane with `Z` flag, toggle restores.
* ⬇️ **Drop-down panel** — ``Ctrl-a ` `` summons a session-wide drawer (30% of the height by default); the same shell waits in every window.
* 🗂️ **Windows with context** — `*` active, auto-name, `c/n/p/0-9/l`.
* 📐 **Layouts you keep** — `Ctrl-a L` save/restore window tree + commands.
* ❄️ **Freeze** — `Ctrl-a f` locks input, output keeps flowing.
* 📋 **Copy lots, paste any** — `Ctrl-a [` vim mode + mouse drag, `Ctrl-Y` copy, `Ctrl-a ]` / `=` paste; host pastes are bracketed-aware and CRLF-safe.
* 🎨 **True color + themes** — 16/256/RGB, 30+ themes, `Default (terminal)` for classic.
* ⚙️ **Never memorize — `Ctrl-a ?`** — categorized in-app cheatsheet for every pane/window/layout/mouse key, plus `Ctrl-a s` tunable settings.
* 👥 **Multi-client** — smallest wins, overlays stay per-client.
* 🚀 **Self-update** — `qmm update` swaps the binary without killing shells; `qmm restart` / `Ctrl-a R` picks it up while restoring windows and commands.

## Quick start

Requires **Linux** and **Go 1.24+**.

```sh
go install github.com/demongiggle/qmm/cmd/qmm@latest
qmm
```

Or grab `qmm_<os>_<arch>.tar.gz` from [releases](https://github.com/demongiggle/qmm/releases/latest), verify `SHA256SUMS`, put `qmm` on `PATH`. Or build locally:

```sh
git clone https://github.com/demongiggle/qmm.git
cd qmm
make && ./qmm
```

Everyday:

```sh
qmm              # start server if needed, then attach
qmm attach       # attach
qmm rename-session default work  # rename the live session
qmm restart [name]  # relaunch a session, restoring windows and commands
qmm ls/new/kill-session/kill-server  # multi-session ops
qmm update       # self-update
qmm --version
```

Or press `Ctrl-a S`, highlight a session, press `e`, edit and hit Enter.
`qmm ls` and `qmm attach work` use the new name immediately. Panes and clients
stay connected; the old name is free. Both names (including `default`) must be
valid, and another session cannot own the destination. Use 1–64 ASCII letters,
digits, `.`, `_` or `-`; see [name restrictions](docs/usage.md#renaming-a-session).
The running daemon must support rename. Existing shells keep their launch-time
`QMM_SESSION`; new panes get the new name.

Start a [headless session](docs/usage.md#headless-sessions) from a script
and attach when you want to see it.

```sh
qmm new -d dev 'pwd'
qmm split -t dev -h
qmm send-keys -t dev:0.1 'echo hello' Enter
qmm capture-pane -t dev:0.1
qmm attach dev
```

Your first minute (`Ctrl-a` = prefix, press-release then next key):

> 💡 Forgot a key? Press `Ctrl-a ?` anytime — the built-in cheatsheet shows you how to operate qmm, no docs needed.

1. `Ctrl-a |` / `-` split, new pane takes focus.
2. `Ctrl-a c`, then `Ctrl-a n` / `p` for windows.
3. `Ctrl-a q` + number jumps to pane.
4. `Ctrl-a z` floats/restores, `` Ctrl-a ` `` drops the panel down, `Ctrl-a [` + `v`/`y` copies.
5. `Ctrl-a d`, then `qmm attach` — all still there.

## Docs

Details moved out of this front page:

* [Usage](docs/usage.md) — keys, panes/windows, copy mode, mouse, layouts, shutdown.
* [Configuration](docs/configuration.md) — `config.toml`, `layouts.toml`, sockets, logs, env vars.
* [Staying up to date](docs/update.md) — `qmm update --arch --pre` behavior.
* [Architecture](docs/architecture.md) — server map, flows, tests.
* [Development](docs/development.md) — `make check/release`, smoke checklist.
* [Investigations](docs/investigations/) — copy-keys, cursor blink notes.

## Current scope

Early and intentionally small: Linux-focused, reflowable line scrollback (no alt-screen history), small TOML config, no plugins.

One binary you can understand at a glance.
