#!/usr/bin/env bash
# Agent Companion — macOS installer.
#
# Builds the agentc daemon from this checkout, installs it to ~/.local/bin and
# runs it as a launchd user agent (the macOS stand-in for the Linux systemd
# user service). Optionally builds the desktop app into /Applications.
#
#   ./install-mac.sh                 install / upgrade the daemon
#   ./install-mac.sh --desktop       also build and install "Agent Companion.app"
#   ./install-mac.sh --port 9500     use another local port (default 9473)
#   ./install-mac.sh --uninstall     stop and remove the daemon service and binaries
#                                    (keeps ~/.config/agentc and ~/.local/state/agentc)
#
# Re-running it upgrades in place; the tunnel URL and paired devices are kept.

set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LABEL="dev.agentc.agentc"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
BIN_DIR="$HOME/.local/bin"
LOG_DIR="$HOME/Library/Logs/agentc"
DOMAIN="gui/$(id -u)"

WITH_DESKTOP=0
UNINSTALL=0
PORT=""

bold() { printf '\033[1m%s\033[0m\n' "$*"; }
step() { printf '\n\033[1;34m==>\033[0m \033[1m%s\033[0m\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --desktop) WITH_DESKTOP=1 ;;
    --uninstall) UNINSTALL=1 ;;
    --port) PORT="${2:?--port needs a value}"; shift ;;
    -h|--help) sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
  shift
done

[[ "$(uname -s)" == "Darwin" ]] || die "this installer is for macOS; on Linux use: agentc install"

stop_service() {
  if launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1; then
    launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || launchctl bootout "$DOMAIN" "$PLIST" 2>/dev/null || true
    # bootout returns before the job is fully gone; wait so bootstrap doesn't race it.
    for _ in $(seq 1 50); do
      launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1 || break
      sleep 0.2
    done
  fi
}

# ---------------------------------------------------------------- uninstall
if [[ $UNINSTALL == 1 ]]; then
  step "Removing the agentc service"
  stop_service
  rm -f "$PLIST" && echo "removed $PLIST"
  # Only agentc's own tunnels: its quick tunnel to the local port, or its token-file named tunnel.
  pkill -f 'cloudflared tunnel --no-autoupdate --url http://127\.0\.0\.1:' 2>/dev/null && echo "stopped the agentc cloudflared tunnel" || true
  pkill -f "cloudflared .*--token-file $HOME/.config/agentc/" 2>/dev/null || true
  for f in agentc claudr agyr; do
    [[ -e "$BIN_DIR/$f" || -L "$BIN_DIR/$f" ]] && rm -f "$BIN_DIR/$f" && echo "removed $BIN_DIR/$f"
  done
  if [[ -d "/Applications/Agent Companion.app" ]]; then
    rm -rf "/Applications/Agent Companion.app" && echo "removed /Applications/Agent Companion.app"
  fi
  echo
  bold "Uninstalled."
  echo "Config, identity key and paired devices are kept in ~/.config/agentc and ~/.local/state/agentc."
  echo "Delete those folders too for a completely clean removal. Shared terminals (tmux) may"
  echo "still be running; close them with: pkill -f 'tmux -S .*agentc'"
  exit 0
fi

# ------------------------------------------------------------ prerequisites
step "Checking prerequisites"

if ! command -v brew >/dev/null 2>&1; then
  for b in /opt/homebrew/bin/brew /usr/local/bin/brew; do
    [[ -x "$b" ]] && eval "$("$b" shellenv)" && break
  done
fi
command -v brew >/dev/null 2>&1 || die "Homebrew is required. Install it from https://brew.sh and run this again."
xcode-select -p >/dev/null 2>&1 || die "Xcode Command Line Tools are required: run  xcode-select --install"

need=(go cloudflared tmux)
[[ $WITH_DESKTOP == 1 ]] && need+=(node)
missing=()
for f in "${need[@]}"; do command -v "$f" >/dev/null 2>&1 || missing+=("$f"); done
if [[ ${#missing[@]} -gt 0 ]]; then
  echo "installing with Homebrew: ${missing[*]}"
  brew install "${missing[@]}"
fi

# go.mod pins a toolchain; Go downloads it automatically if the installed one is older.
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
echo "go:          $(go version | awk '{print $3}')"
echo "cloudflared: $(cloudflared --version 2>&1 | head -1 | awk '{print $3}')"
echo "tmux:        $(tmux -V)"

agents=()
command -v claude >/dev/null 2>&1 && agents+=("claude ($(command -v claude))")
[[ -x "$HOME/.local/bin/claude" ]] && agents+=("claude ($HOME/.local/bin/claude)")
command -v agy    >/dev/null 2>&1 && agents+=("agy")
command -v codex  >/dev/null 2>&1 && agents+=("codex")
if [[ ${#agents[@]} -eq 0 ]]; then
  warn "no coding agent found (claude, agy or codex). Install one, e.g. Claude Code: https://claude.com/claude-code"
else
  echo "agents:      ${agents[*]}"
fi

# ----------------------------------------------------------------- build
step "Building agentc"
BUILD_DIR="$(mktemp -d)"
trap 'rm -rf "$BUILD_DIR"' EXIT
VERSION="$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' "$REPO/desktop/package.json" | head -1)"
( cd "$REPO/daemon" && go build -trimpath -ldflags "-X main.version=${VERSION:-dev}" -o "$BUILD_DIR/agentc" . )
echo "built agentc ${VERSION:-dev} ($(uname -m))"

# ---------------------------------------------------------------- install
step "Installing agentc to $BIN_DIR"
stop_service   # so the binary isn't replaced under a running daemon
install_args=(install --no-service)
[[ -n "$PORT" ]] && install_args+=(--port "$PORT")
"$BUILD_DIR/agentc" "${install_args[@]}"

# ---------------------------------------------------------------- launchd
step "Setting up the launchd service ($LABEL)"
mkdir -p "$(dirname "$PLIST")" "$LOG_DIR"

# launchd starts agents with a bare PATH; give the daemon the one this shell
# has (Homebrew, the agents' install dirs), with ~/.local/bin first.
SVC_PATH="$BIN_DIR"
for d in /opt/homebrew/bin /opt/homebrew/sbin /usr/local/bin $(tr ':' ' ' <<<"$PATH") /usr/bin /bin /usr/sbin /sbin; do
  [[ -d "$d" && ":$SVC_PATH:" != *":$d:"* ]] && SVC_PATH="$SVC_PATH:$d"
done
# Pin TMPDIR so the daemon's local socket is where the desktop app looks for it.
SVC_TMP="$(getconf DARWIN_USER_TEMP_DIR 2>/dev/null || echo "${TMPDIR:-/tmp/}")"

xml() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' <<<"$1"; }

cat >"$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>$(xml "$BIN_DIR/agentc")</string>
    <string>serve</string>
  </array>
  <key>WorkingDirectory</key>
  <string>$(xml "$HOME")</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>$(xml "$SVC_PATH")</string>
    <key>HOME</key>
    <string>$(xml "$HOME")</string>
    <key>TMPDIR</key>
    <string>$(xml "$SVC_TMP")</string>
    <key>LANG</key>
    <string>${LANG:-en_US.UTF-8}</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>3</integer>
  <!-- Like systemd KillMode=process: stopping the daemon leaves tmux terminals and
       the cloudflared tunnel running, so the tunnel URL survives restarts/upgrades. -->
  <key>AbandonProcessGroup</key>
  <true/>
  <key>ExitTimeOut</key>
  <integer>60</integer>
  <key>ProcessType</key>
  <string>Interactive</string>
  <key>StandardOutPath</key>
  <string>$(xml "$LOG_DIR/agentc.log")</string>
  <key>StandardErrorPath</key>
  <string>$(xml "$LOG_DIR/agentc.log")</string>
</dict>
</plist>
EOF
plutil -lint "$PLIST" >/dev/null || die "generated plist is invalid: $PLIST"
echo "wrote $PLIST"

launchctl bootstrap "$DOMAIN" "$PLIST"
launchctl enable "$DOMAIN/$LABEL" 2>/dev/null || true
echo "service started (logs: $LOG_DIR/agentc.log)"

# ----------------------------------------------------------- PATH in shell
if [[ ":$PATH:" != *":$BIN_DIR:"* ]]; then
  rc="$HOME/.zshrc"
  [[ "${SHELL:-}" == */bash ]] && rc="$HOME/.bash_profile"
  if ! grep -qs 'agentc: ~/.local/bin' "$rc"; then
    printf '\n# agentc: ~/.local/bin on PATH\nexport PATH="$HOME/.local/bin:$PATH"\n' >>"$rc"
    echo "added $BIN_DIR to PATH in $rc (open a new terminal to pick it up)"
  fi
fi

# ----------------------------------------------------------------- desktop
if [[ $WITH_DESKTOP == 1 ]]; then
  step "Building the desktop app (this takes a few minutes)"
  (
    cd "$REPO/desktop"
    npm ci --no-audit --no-fund
    npm run package:mac
  )
  app="$(find "$REPO/desktop/release" -maxdepth 2 -name 'Agent Companion.app' -type d | head -1)"
  [[ -n "$app" ]] || die "build finished but no 'Agent Companion.app' in desktop/release"
  rm -rf "/Applications/Agent Companion.app"
  ditto "$app" "/Applications/Agent Companion.app"
  # Locally built and unsigned: clear quarantine so Gatekeeper opens it without prompting.
  xattr -dr com.apple.quarantine "/Applications/Agent Companion.app" 2>/dev/null || true
  echo "installed /Applications/Agent Companion.app"
  dmg="$(ls -t "$REPO"/desktop/release/*.dmg 2>/dev/null | head -1 || true)"
  [[ -n "$dmg" ]] && echo "shareable disk image: $dmg"
fi

# ------------------------------------------------------------------ status
step "Waiting for the daemon"
# A fresh Cloudflare quick tunnel takes a few seconds to get its public URL.
for _ in $(seq 1 60); do
  out="$("$BIN_DIR/agentc" status 2>/dev/null || true)"
  if grep -qE 'public URL: +https?://|, error' <<<"$out"; then break; fi
  sleep 0.5
done
"$BIN_DIR/agentc" status || warn "agentc isn't answering yet; check $LOG_DIR/agentc.log"

echo
bold "Agent Companion is installed."
echo "  Pair a phone or the desktop app:  agentc pair"
echo "  Status:                           agentc status"
echo "  Restart the daemon:               launchctl kickstart -k $DOMAIN/$LABEL"
echo "  Logs:                             tail -f $LOG_DIR/agentc.log"
echo "  Uninstall:                        $REPO/install-mac.sh --uninstall"
[[ $WITH_DESKTOP == 1 ]] && echo "  Desktop app:                      open -a 'Agent Companion'"
exit 0
