#!/bin/bash
# A daemon of its own for trying the app on a real phone over USB: separate folders, port and tmux, a test agent
# and a stand-in Claude Code. It never touches the agentc service installed on this machine, and the phone needs
# no network: adb carries the connection.
#
#   scripts/phone/daemon.sh build      build agentc and the test agent from this checkout
#   scripts/phone/daemon.sh start      start it and route the phone's port to it (adb reverse)
#   scripts/phone/daemon.sh pair       open a pairing link on the phone; confirm it there
#   scripts/phone/daemon.sh stop       an orderly stop, as an upgrade does
#   scripts/phone/daemon.sh kill9      as a crash or a power cut
#   scripts/phone/daemon.sh status     agentc status (also lists what a restart would interrupt)
#   scripts/phone/daemon.sh tmux ...   the daemon's own tmux (e.g. tmux capture-pane -p -J -t <session>)
#   scripts/phone/daemon.sh cleanup    stop everything and delete its folder
#
# AGENTC_BIN=<path> runs another agentc binary (an older release, to see the new app against it); give that one
# its own AGENTC_PHONE_ROOT and AGENTC_PHONE_PORT. With several phones attached, set ANDROID_SERIAL.
set -euo pipefail
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ROOT="${AGENTC_PHONE_ROOT:-/tmp/agentc-phone-check}"
PORT="${AGENTC_PHONE_PORT:-19573}"
BIN="${AGENTC_BIN:-$ROOT/agentc}"
ADB="${ADB:-$(command -v adb || echo "${ANDROID_HOME:-$HOME/android-sdk}/platform-tools/adb")}"
for d in "$HOME/tools/go-dl/go/bin" "$HOME/.local/go/bin" /usr/local/go/bin; do [ -x "$d/go" ] && PATH="$d:$PATH"; done

mkdir -p "$ROOT"/{home/project,cfg/agentc,st,dt,rt,fake,tmp,bin}
REAL_HOME="$HOME"
export HOME="$ROOT/home" SHELL=/bin/bash XDG_CONFIG_HOME="$ROOT/cfg" XDG_STATE_HOME="$ROOT/st" XDG_DATA_HOME="$ROOT/dt" XDG_RUNTIME_DIR="$ROOT/rt"
export AGENTC_FAKE_ACP="$ROOT/fakeacp" FAKEACP_STATE_DIR="$ROOT/fake" TMPDIR="$ROOT/tmp"
# Its graphical desktop is a test screen (four coloured quarters, a square at the pointer), never this machine's own.
export AGENTC_DESKTOP=on AGENTC_DESKTOP_FAKE="${AGENTC_PHONE_DESKTOP:-1280x720}" AGENTC_DESKTOP_FAKE_LOG="$ROOT/desktop-events.jsonl"
SOCK="$ROOT/rt/agentc/agentc.sock"

# Claude Code here is the stand-in the laptop tests use: it understands [background:<cmd>], [schedule:<prompt>],
# [subagent], [finish] and [unschedule] in a prompt, and otherwise answers "Done: <prompt>".
cat > "$ROOT/bin/claude" <<W
#!/bin/sh
exec "$(command -v node)" "$REPO/desktop/e2e/fake-claude.mjs" "\$@"
W
chmod +x "$ROOT/bin/claude"
[ -f "$ROOT/cfg/agentc/config.json" ] || cat > "$ROOT/cfg/agentc/config.json" <<C
{"tunnel":"none","listen":"127.0.0.1:$PORT","publicUrl":"http://127.0.0.1:$PORT","agyPath":"/nonexistent/agy","claudePath":"$ROOT/bin/claude","codexPath":"/nonexistent/codex"}
C

running() { [ -f "$ROOT/pid" ] && kill -0 "$(cat "$ROOT/pid")" 2>/dev/null; }

case "${1:-status}" in
  build)
    # The page that share links open goes into the daemon's binary; without it the app offers no Share.
    HOME="$REAL_HOME" "$REPO/scripts/build-share-page.sh" || echo "the page for share links was not built (npm ci in desktop/ first): this daemon will offer none"
    (cd "$REPO/daemon" && HOME="$REAL_HOME" go build -ldflags "-X main.version=$(git -C "$REPO" describe --tags --always --dirty 2>/dev/null || echo dev)" -o "$ROOT/agentc" . \
      && HOME="$REAL_HOME" go build -o "$ROOT/fakeacp" ./cmd/fakeacp)
    "$ROOT/agentc" version
    ;;
  start)
    [ -x "$BIN" ] || { echo "no daemon at $BIN: run '$0 build' first"; exit 1; }
    if running; then echo "already running ($(cat "$ROOT/pid"))"; else
      rm -f "$SOCK"
      setsid nohup "$BIN" serve --listen "127.0.0.1:$PORT" >> "$ROOT/daemon.log" 2>&1 < /dev/null &
      echo $! > "$ROOT/pid"
      for _ in $(seq 1 100); do [ -S "$SOCK" ] && break; sleep 0.1; done
      [ -S "$SOCK" ] || { echo "did not start:"; tail -5 "$ROOT/daemon.log"; exit 1; }
      echo "started $(cat "$ROOT/pid") on 127.0.0.1:$PORT"
    fi
    "$ADB" reverse "tcp:$PORT" "tcp:$PORT" >/dev/null && echo "the phone's 127.0.0.1:$PORT now leads here"
    ;;
  stop)
    if [ -f "$ROOT/pid" ]; then
      kill "$(cat "$ROOT/pid")" 2>/dev/null || true
      for _ in $(seq 1 100); do kill -0 "$(cat "$ROOT/pid")" 2>/dev/null || break; sleep 0.1; done
      rm -f "$ROOT/pid"; echo stopped
    fi
    ;;
  kill9)
    if [ -f "$ROOT/pid" ]; then kill -9 "$(cat "$ROOT/pid")" 2>/dev/null || true; rm -f "$ROOT/pid"; echo killed; fi
    ;;
  pair)
    out=$("$BIN" pair --no-qr --url "http://127.0.0.1:$PORT" 2>&1)
    link=$(echo "$out" | grep -o "http://127\.0\.0\.1:$PORT/p/[^ ]*" | head -1)
    [ -n "$link" ] || { echo "no pairing link in: $out"; exit 1; }
    id=${link#*/p/}; id=${id%%#*}; frag=${link#*#}
    "$ADB" shell "am start -a android.intent.action.VIEW -d 'agentc://pair?u=http%3A%2F%2F127.0.0.1%3A$PORT&p=$id&$frag'" >/dev/null 2>&1
    echo "pairing link opened on the phone: check the fingerprint there against 'status' and tap Pair"
    ;;
  status) "$BIN" status 2>&1 | head -30 ;;
  tmux)   shift; tmux -S "$ROOT/rt/agentc/tmux.sock" "$@" ;;
  cleanup)
    if running; then kill "$(cat "$ROOT/pid")" 2>/dev/null || true; sleep 1; fi
    [ -S "$ROOT/rt/agentc/tmux.sock" ] && tmux -S "$ROOT/rt/agentc/tmux.sock" kill-server 2>/dev/null || true
    "$ADB" reverse --remove "tcp:$PORT" 2>/dev/null || true
    rm -rf "$ROOT"; echo "removed $ROOT"
    ;;
  *) sed -n '2,17p' "$0"; exit 2 ;;
esac
