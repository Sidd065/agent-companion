#!/usr/bin/env bash
# The daemon as a real launchd service on a real Mac: installed, found, upgraded, crashed, removed.
#
# What `agentc install` does on macOS cannot be tried anywhere else: it talks to launchd. This script goes
# through a user's first hour with it and checks each step. It is run on a macOS build machine
# (.github/workflows/macos.yml).
#
# It installs the daemon for the user who runs it and takes it away again at the end, so it REPLACES a real
# installation: it refuses to run unless CI is set, or --replace-my-installation is given.
#
#   scripts/mac-service-check.sh [--replace-my-installation]
#
# Needs: go, tmux. Written for the bash macOS ships (3.2).

set -uo pipefail

[[ "$(uname -s)" == "Darwin" ]] || { echo "this check is for macOS"; exit 2; }
if [[ -z "${CI:-}" && "${1:-}" != "--replace-my-installation" ]]; then
  echo "this installs, restarts and removes the agentc service of the user running it."
  echo "On a Mac where agentc is in use, that is your real daemon. To go ahead anyway:"
  echo "  $0 --replace-my-installation"
  exit 2
fi

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LABEL="dev.agentc.agentc"
TARGET="gui/$(id -u)/$LABEL"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
LOG="$HOME/Library/Logs/agentc/agentc.log"
AGENTC="$HOME/.local/bin/agentc"
WORK="$(mktemp -d)"
FAILED=0

ok()   { printf '  ok    %s\n' "$*"; }
bad()  { printf '  FAIL  %s\n' "$*"; FAILED=$((FAILED + 1)); }
step() { printf '\n== %s\n' "$*"; }
check() { # check "what" command...
  local what="$1"; shift
  if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what"; fi
}
daemon_pid() { launchctl print "$TARGET" 2>/dev/null | awk '$1 == "pid" && $2 == "=" { print $3; exit }'; }
wait_for() { # wait_for seconds command...
  local n="$1"; shift
  local i=0
  while [[ $i -lt $((n * 5)) ]]; do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 0.2
    i=$((i + 1))
  done
  return 1
}
answers() { "$AGENTC" status; }
# What `agentc status` says first. Read whole and then looked at: `status | grep -q` ends grep at the first
# match, the command still writing is then killed for it, and under pipefail the check fails for no reason.
status_line() { "$AGENTC" status 2>&1 | head -1 || true; }

cleanup() {
  launchctl bootout "$TARGET" >/dev/null 2>&1 || true
  rm -f "$PLIST"
  pkill -f "tmux -S .*agentc" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

step "Build"
( cd "$REPO/daemon" && go build -trimpath -ldflags "-X main.version=check-one" -o "$WORK/agentc-one" . ) || { bad "build"; exit 1; }
( cd "$REPO/daemon" && go build -trimpath -ldflags "-X main.version=check-two" -o "$WORK/agentc-two" . ) || { bad "build"; exit 1; }
( cd "$REPO/daemon" && go build -trimpath -o "$WORK/agentctl" ./cmd/agentctl ) || { bad "build"; exit 1; }
ok "two builds, to tell an upgrade from a restart, and the scripting client"

# No tunnel: this check is about launchd, and must not open an address on the internet.
mkdir -p "$HOME/.config/agentc"
if [[ ! -f "$HOME/.config/agentc/config.json" ]]; then
  printf '{"port": 19473, "tunnel": "none"}\n' > "$HOME/.config/agentc/config.json"
fi
launchctl bootout "$TARGET" >/dev/null 2>&1 || true

step "A first install"
"$WORK/agentc-one" install > "$WORK/install-one.txt" 2>&1
code=$?
sed 's/^/    /' "$WORK/install-one.txt"
[[ $code -eq 0 ]] && ok "agentc install ended well" || bad "agentc install ended with $code"
check "the service file is a valid property list" plutil -lint "$PLIST"
check "launchd has the service" launchctl print "$TARGET"
wait_for 20 answers && ok "the daemon answers 'agentc status'" || bad "the daemon does not answer"
line="$(status_line)"
[[ "$line" == "agentc daemon check-one "* ]] && ok "it is the version that was installed" || bad "status does not say check-one: $line"
grep -q "Next: run" "$WORK/install-one.txt" && ok "install says how to pair" || bad "install does not say how to pair"
grep -q "systemctl\|loginctl" "$WORK/install-one.txt" && bad "install talks about systemd on a Mac" || ok "nothing about systemd"
svc_path="$(/usr/libexec/PlistBuddy -c 'Print :EnvironmentVariables:PATH' "$PLIST" 2>/dev/null)"
echo "    service PATH: $svc_path"
case "$svc_path" in "$HOME/.local/bin:"*) ok "the service PATH starts with ~/.local/bin" ;; *) bad "the service PATH does not start with ~/.local/bin" ;; esac
tmux_dir="$(dirname "$(command -v tmux)")"
case ":$svc_path:" in *":$tmux_dir:"*) ok "the service can find tmux ($tmux_dir)" ;; *) bad "the service PATH lacks $tmux_dir, where tmux is" ;; esac
PID1="$(daemon_pid)"
[[ -n "$PID1" ]] && ok "the daemon runs as pid $PID1" || bad "launchd reports no pid"

step "Found from anywhere"
# A command started by cron, or over ssh on some setups, has no TMPDIR. The daemon's socket is below the
# user's own temporary directory, which such a command would not find under /tmp.
env -u TMPDIR "$AGENTC" status > "$WORK/no-tmpdir.txt" 2>&1 && ok "'agentc status' without TMPDIR finds the daemon" || { bad "'agentc status' without TMPDIR: $(head -2 "$WORK/no-tmpdir.txt")"; }
env -i HOME="$HOME" PATH="/usr/bin:/bin" "$AGENTC" status > "$WORK/bare.txt" 2>&1 && ok "'agentc status' from a bare environment finds the daemon" || bad "'agentc status' from a bare environment: $(head -2 "$WORK/bare.txt")"
# And a shell, or a tool, that has set a temporary directory of its own.
mkdir -p "$WORK/own-tmp"
TMPDIR="$WORK/own-tmp" "$AGENTC" status > "$WORK/own-tmp.txt" 2>&1 && ok "'agentc status' with another TMPDIR finds the daemon" || bad "'agentc status' with another TMPDIR: $(head -2 "$WORK/own-tmp.txt")"

step "What the daemon knows about this Mac"
sock="$(getconf DARWIN_USER_TEMP_DIR)agentc-$(id -u)/agentc/agentc.sock"
[[ -S "$sock" ]] && ok "its socket is in the user's own temporary directory" || bad "no socket at $sock"
health="$(curl -s --max-time 10 --unix-socket "$sock" http://agentc/local/status)"
echo "    $(printf '%s' "$health" | head -c 300)"
[[ "$health" == *'"version":"check-one"'* ]] && ok "the local status answers over the socket" || bad "no status over the socket"

step "A terminal, opened through the daemon"
# The daemon's shared terminals live in a tmux server it starts. They have to outlive the daemon: that is why
# an upgrade does not close what is open in them.
export AGENTCTL_CREDS="$WORK/agentctl-host.json"
port="$(sed -n 's/.*"port": *\([0-9]*\).*/\1/p' "$HOME/.config/agentc/config.json" | head -1)"
url="http://127.0.0.1:${port:-9473}"
if "$WORK/agentctl" --url "$url" pair --local > "$WORK/pair.txt" 2>&1; then
  ok "paired the scripting client through the local socket"
else
  bad "could not pair the scripting client: $(head -2 "$WORK/pair.txt")"
fi
"$WORK/agentctl" --url "$url" call term.create "{\"kind\":\"shell\",\"cwd\":\"$HOME\",\"name\":\"check\",\"cols\":80,\"rows\":24,\"sessionId\":\"\",\"remainOnExit\":true}" > "$WORK/term.txt" 2>&1 \
  && ok "the daemon opened a terminal" || bad "term.create: $(head -3 "$WORK/term.txt")"
wait_for 10 pgrep -f "tmux -S .*agentc" && ok "its tmux server runs" || bad "no tmux server"

step "An upgrade (nothing at work, so no question is asked)"
TMUX_BEFORE="$(pgrep -f "tmux -S .*agentc" | sort | tr '\n' ' ')"
"$WORK/agentc-two" install < /dev/null > "$WORK/install-two.txt" 2>&1
code=$?
sed 's/^/    /' "$WORK/install-two.txt"
[[ $code -eq 0 ]] && ok "the second install ended well" || bad "the second install ended with $code"
wait_for 20 answers && ok "the daemon answers again" || bad "the daemon does not answer after the upgrade"
line="$(status_line)"
[[ "$line" == "agentc daemon check-two "* ]] && ok "it is the new version" || bad "status does not say check-two: $line"
PID2="$(daemon_pid)"
[[ -n "$PID2" && "$PID2" != "$PID1" ]] && ok "a new process ($PID1 -> $PID2)" || bad "the daemon was not restarted (pid $PID1 -> $PID2)"
grep -q "Next: run" "$WORK/install-two.txt" && ok "an upgrade with nothing paired still says how to pair" || true
TMUX_AFTER="$(pgrep -f "tmux -S .*agentc" | sort | tr '\n' ' ')"
if [[ -n "$TMUX_BEFORE" ]]; then
  [[ "$TMUX_BEFORE" == "$TMUX_AFTER" ]] && ok "the shared terminals' tmux survived the restart (pid $TMUX_BEFORE)" || bad "tmux was replaced by the restart ($TMUX_BEFORE -> $TMUX_AFTER)"
else
  echo "    (no tmux server was running before the upgrade: nothing to compare)"
fi

step "A crash"
kill -9 "$PID2"
wait_for 30 answers && ok "launchd started the daemon again" || bad "the daemon stayed down after it was killed"
PID3="$(daemon_pid)"
[[ -n "$PID3" && "$PID3" != "$PID2" ]] && ok "a new process ($PID2 -> $PID3)" || bad "no new process after the crash ($PID2 -> $PID3)"

step "The installing command is killed halfway"
# Between taking the old service out of launchd and putting the new one in, no daemon runs and nothing would
# start one. `agentc install` dies right there when it was started by an agent of the very daemon it restarts
# (stopping the daemon ends its agents and what they run). The daemon has to come back all the same.
mkdir -p "$WORK/slow"
cat > "$WORK/slow/launchctl" <<'EOS'
#!/bin/sh
# The real launchctl, with time to be killed in before the service is put back.
[ "$1" = bootstrap ] && /bin/sleep 4
exec /bin/launchctl "$@"
EOS
chmod +x "$WORK/slow/launchctl"
PATH="$WORK/slow:$PATH" "$WORK/agentc-one" install < /dev/null > "$WORK/install-killed.txt" 2>&1 &
installer=$!
if wait_for 30 bash -c "! launchctl print '$TARGET'"; then
  kill -9 "$installer" 2>/dev/null
  wait "$installer" 2>/dev/null
  ok "killed the installing command while no daemon was running"
  wait_for 40 answers && ok "the daemon came back by itself" || bad "the daemon stayed down after the installing command was killed"
  line="$(status_line)"
  [[ "$line" == "agentc daemon check-one "* ]] && ok "as the version that was being installed" || bad "status says: $line"
else
  bad "the service was never taken out of launchd"
  kill -9 "$installer" 2>/dev/null
  sed 's/^/    /' "$WORK/install-killed.txt"
fi

step "Stopped"
launchctl bootout "$TARGET"
wait_for 70 bash -c "! launchctl print '$TARGET'" && ok "the service is gone from launchd" || bad "the service is still in launchd"
"$AGENTC" status > "$WORK/stopped.txt" 2>&1
code=$?
sed 's/^/    /' "$WORK/stopped.txt"
[[ $code -ne 0 ]] && ok "'agentc status' says it is not running" || bad "'agentc status' still answers"
grep -q "launchctl bootstrap gui/$(id -u) $PLIST" "$WORK/stopped.txt" && ok "and says how to start it on a Mac" || bad "the hint is not the one for macOS"
launchctl bootstrap "gui/$(id -u)" "$PLIST" && wait_for 20 answers && ok "the command it names starts the daemon" || bad "the command it names did not start the daemon"
# The scripting client was paired for this check only.
dev="$("$AGENTC" devices 2>/dev/null | awk '$2 == "agentctl" { print $1; exit }')"
if [[ -n "$dev" ]]; then "$AGENTC" devices revoke "$dev" >/dev/null 2>&1 && ok "unpaired the scripting client again" || bad "could not unpair the scripting client"; fi
launchctl bootout "$TARGET" >/dev/null 2>&1 || true

step "The log"
[[ -s "$LOG" ]] && ok "the daemon wrote to $LOG" || bad "nothing in $LOG"
tail -5 "$LOG" | sed 's/^/    /'

echo
if [[ $FAILED -eq 0 ]]; then
  echo "All checks passed."
else
  echo "$FAILED check(s) failed."
fi
exit $(( FAILED > 0 ? 1 : 0 ))
