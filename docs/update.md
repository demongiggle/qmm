# Staying up to date

```sh
qmm update               # install the latest stable release
qmm update --arch arm64   # pick a different architecture
qmm update --pre          # also consider release candidates
qmm update --help
```

`qmm update` reads the latest GitHub release, compares its tag with the
running binary's version, and downloads the `qmm_<os>_<arch>.tar.gz` asset
for this platform. It extracts the single `qmm` executable inside and
installs it beside the running binary with an atomic rename. The download URL must be an HTTPS
`github.com/demongiggle/qmm/releases/download/...` URL; the new binary is
written beside the executable and moved into place with an atomic rename. If
the installed version is already current or newer, nothing is downloaded.
Without `--pre` only stable releases are considered; with `--pre`, drafts are
ignored and the highest-versioned release with a matching asset wins.
`--arch` accepts `amd64`, `arm64`, `x86_64`, `aarch64`, or `os_arch` (the OS
must match the host). Release assets are built for Linux (`amd64`, `arm64`),
macOS (`amd64`, `arm64`), and FreeBSD (`amd64`); qmm is developed and tested
on Linux, and the other Unix builds are cross-compiled.

Release builds stamp their Git tag into the binary, so `qmm --version`
reports something like `qmm v0.2.0`. Untagged builds (including `go install`
builds) report `qmm dev` and always install the latest release, even if the
binary on disk is already current.

A detached qmm server keeps running the old binary after an update: existing
windows, panes, and shells are never interrupted. New clients and servers
start from the updated binary right away. (qmm never restarts sessions on its
own during `qmm update`.)

When you want the running session itself to use the new version, run
`qmm restart` from another terminal, or press `Ctrl-a R` inside the session
and confirm. Restart saves every window's layout, working directories, and
foreground commands, exits the old daemon, launches a fresh daemon from the
updated executable, and reattaches you; the old processes are started fresh.
A session still running a qmm build from before restart support needs one
manual `qmm kill-server` followed by `qmm` before it can be restarted this way.
