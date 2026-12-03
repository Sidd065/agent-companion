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
ok "two builds, to tell an upgrade from a restart"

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
"$AGENTC" status | grep -q "agentc daemon check-one" && ok "it is the version that was installed" || bad "status does not say check-one: $("$AGENTC" status | head -1)"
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

step "What the daemon knows about this Mac"
sock="$(getconf DARWIN_USER_TEMP_DIR)agentc-$(id -u)/agentc/agentc.sock"
[[ -S "$sock" ]] && ok "its socket is in the user's own temporary directory" || bad "no socket at $sock"
health="$(curl -s --max-time 10 --unix-socket "$sock" http://agentc/local/status)"
echo "    $(printf '%s' "$health" | head -c 300)"
printf '%s' "$health" | grep -q '"version":"check-one"' && ok "the local status answers over the socket" || bad "no status over the socket"

step "An upgrade (nothing at work, so no question is asked)"
TMUX_BEFORE="$(pgrep -f "tmux -S .*agentc" | sort | tr '\n' ' ')"
"$WORK/agentc-two" install < /dev/null > "$WORK/install-two.txt" 2>&1
code=$?
sed 's/^/    /' "$WORK/install-two.txt"
[[ $code -eq 0 ]] && ok "the second install ended well" || bad "the second install ended with $code"
wait_for 20 answers && ok "the daemon answers again" || bad "the daemon does not answer after the upgrade"
"$AGENTC" status | grep -q "agentc daemon check-two" && ok "it is the new version" || bad "status does not say check-two: $("$AGENTC" status | head -1)"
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

step "Stopped"
launchctl bootout "$TARGET"
wait_for 70 bash -c "! launchctl print '$TARGET'" && ok "the service is gone from launchd" || bad "the service is still in launchd"
"$AGENTC" status > "$WORK/stopped.txt" 2>&1
code=$?
sed 's/^/    /' "$WORK/stopped.txt"
[[ $code -ne 0 ]] && ok "'agentc status' says it is not running" || bad "'agentc status' still answers"
grep -q "launchctl kickstart" "$WORK/stopped.txt" && ok "and says how to start it on a Mac" || bad "the hint is not the one for macOS"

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
