#!/bin/sh
# Record assets/demo.gif on the latest UI.
#
# Builds qmm, runs it in tmux with an isolated socket/config, drives a real
# client through the demo choreography with send-keys, and snapshots the pane
# with `capture-pane -e` every ~200ms. scripts/render-demo.py turns the
# snapshots into the GIF. Requirements: tmux, bash, htop, python3, Pillow, gifski.
#
# Env: DEMO_OUT (default assets/demo.gif), KEEP_DEMO_FRAMES=1 keeps the raw
# snapshots under the printed work directory.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out=${DEMO_OUT:-$root/assets/demo.gif}
cols=118
rows=36
tsock=qmm-demo-rec

work=$(mktemp -d)
mkdir -p "$work/bin" "$work/frames" "$work/home"
touch "$work/home/.hushlogin"
mkdir -m 700 "$work/sock"

stop_servers() {
	tmux -L "$tsock" kill-server 2>/dev/null || true
	env -u QMM_SESSION QMM_SOCKET_DIR="$work/sock" "$work/qmm" kill-server --all 2>/dev/null || true
}
cleanup() {
	stop_servers
	if [ "${KEEP_DEMO_FRAMES:-}" = "1" ]; then
		printf 'kept work directory: %s\n' "$work"
	else
		rm -rf "$work"
	fi
}
trap cleanup EXIT

printf 'building qmm...\n'
(cd "$root" && go build -o "$work/qmm" ./cmd/qmm)

# --- demo pane programs -------------------------------------------------
cat > "$work/bin/qmm-log" <<'EOF'
#!/usr/bin/env python3
import random, time
levels = [("INFO", "36", 55), ("DEBUG", "90", 20), ("WARN", "33", 15), ("ERROR", "31", 10)]
msgs = [
    "worker={w} latency={n}ms GET /api/v1/items id={i}",
    "batch flush n={n} queue=outbox",
    "cache hit key=item:{i} ttl={n}s",
    "slow endpoint=db-primary after {n}ms",
    "retry={n} upstream=127.0.0.1:{p}",
    "timeout after {n}ms id={i}",
    "conn id={i} opened from 10.0.0.{n}",
    "gc pause={n}ms heap=ok",
]
while True:
    level = random.choices(levels, weights=[w for _, _, w in levels])[0]
    name, color, _ = level
    msg = random.choice(msgs).format(w=random.randint(0, 7), n=random.randint(2, 1800),
                                     i=random.randint(10, 99), p=random.randint(8000, 9000))
    print(f"{time.strftime('%H:%M:%S')} \033[{color}m{name}\033[0m {msg}", flush=True)
    time.sleep(random.uniform(0.07, 0.16))
EOF

cat > "$work/bin/qmm-rain" <<'EOF'
#!/usr/bin/env python3
import random, shutil, sys, time
CHARS = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ=:*+-<>$#%@|/\\"
PALETTE = ["32", "32", "32", "35", "36", "33"]  # SGR color per falling column
rows, cols = shutil.get_terminal_size().lines, shutil.get_terminal_size().columns
heads = {}  # col -> [head_row, color]
out = sys.stdout
out.write("\033[?1049h\033[?25l")
try:
    while True:
        for _ in range(cols // 3):
            c = random.randrange(cols)
            if c not in heads and random.random() < 0.6:
                heads[c] = [-random.randint(0, 4), random.choice(PALETTE)]
        buf = ["\033[H"]
        for y in range(rows):
            line, cur = [], None
            for x in range(cols):
                st = heads.get(x)
                ch, color = " ", None
                if st and 0 <= st[0] - y:
                    age = st[0] - y
                    if age == 0:
                        ch, color = random.choice(CHARS), "97"
                    elif age <= 3:
                        ch, color = random.choice(CHARS), st[1]
                    elif age <= 9:
                        ch, color = random.choice(CHARS), "2;" + st[1]
                if color != cur:
                    line.append(f"\033[{color}m" if color else "\033[0m")
                    cur = color
                line.append(ch)
            buf.append("".join(line))
            if y + 1 < rows:
                buf.append("\r\n")
        out.write("".join(buf))
        out.flush()
        for c in list(heads):
            heads[c][0] += 1
            if heads[c][0] > rows + 8:
                del heads[c]
        time.sleep(0.07)
except KeyboardInterrupt:
    pass
finally:
    out.write("\033[0m\033[?25h\033[?1049l")
EOF

cat > "$work/run.sh" <<EOF
#!/bin/sh
export PATH="$work/bin:\$PATH"
export SHELL=/bin/bash
export HOME="$work/home"
unset QMM_SESSION
export QMM_SOCKET_DIR="$work/sock" QMM_CONFIG="$work/config.toml"
cd "\$HOME"
"$work/qmm"
printf '\n(detached from qmm; reattaching...)\n'
sleep 2
"$work/qmm" attach
sleep 30
EOF
chmod +x "$work/bin/qmm-log" "$work/bin/qmm-rain" "$work/run.sh"

# --- drive a real qmm client in tmux ------------------------------------
tmux -L "$tsock" kill-server 2>/dev/null || true
tmux -L "$tsock" new-session -d -s demo -x "$cols" -y "$rows" "$work/run.sh"

t() { tmux -L "$tsock" send-keys -t demo "$@"; }
type_line() { t -l -- "$1"; t Enter; }
prefix() { t C-a; t -l -- "$1"; }
wait_s() { sleep "$1"; }

stop="$work/stop"
(
	n=0
	while [ ! -e "$stop" ]; do
		n=$((n + 1))
		tmux -L "$tsock" capture-pane -e -p -t demo > "$work/frames/$(printf '%04d' "$n").txt" 2>/dev/null || true
		sleep 0.2
	done
) &
cap_pid=$!

wait_s 1.5
type_line "htop"
wait_s 3
prefix "|"
wait_s 0.8
type_line "qmm-log"
wait_s 3
prefix "-"
wait_s 0.8
type_line "qmm-rain"
wait_s 4
prefix "q"
wait_s 1.2
t -l -- "2"
wait_s 1.2
prefix "z"
wait_s 3.5
prefix "z"
wait_s 1.5
prefix '`'
wait_s 1
type_line "echo in the drop-down; date"
wait_s 2.5
prefix '`'
wait_s 1
prefix "c"
wait_s 1
type_line "htop"
wait_s 3
prefix "p"
wait_s 1.5
prefix "q"
wait_s 1
t -l -- "0"
wait_s 1
prefix "x"
wait_s 1.8
t -l -- "n"
wait_s 1.5
prefix "d"
wait_s 4

touch "$stop"
wait "$cap_pid" 2>/dev/null || true
stop_servers

printf 'rendering %s...\n' "$out"
python3 "$root/scripts/render-demo.py" "$work/frames" "$out"
printf 'wrote %s\n' "$out"
# The EXIT trap (cleanup) removes $work unless KEEP_DEMO_FRAMES=1.
