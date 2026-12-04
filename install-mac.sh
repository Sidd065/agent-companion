#!/usr/bin/env bash
# Agent Companion — macOS installer.
#
# Builds the agentc daemon from this checkout and has it install itself: the
# binary into ~/.local/bin and a launchd agent that keeps it running (what the
# systemd user service is on Linux). Optionally builds the desktop app into
# /Applications.
#
#   ./install-mac.sh                 install / upgrade the daemon
#   ./install-mac.sh --desktop       also build and install "Agent Companion.app"
#   ./install-mac.sh --port 9500     use another local port (default 9473)
#   ./install-mac.sh --force         upgrade even while agents are at work
#   ./install-mac.sh --uninstall     stop and remove the daemon service and binaries
#                                    (keeps ~/.config/agentc and ~/.local/state/agentc)
#
# Re-running it upgrades in place; the tunnel URL and paired devices are kept.
# An upgrade restarts the daemon, which ends what its agents are in the middle
# of: if any are at work it says which and asks first.
#
# This script only gathers what is needed (Homebrew packages, a build). The
# installing is `agentc install`, the same command as on Linux: with a daemon
# binary from a release, run that directly instead.

set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LABEL="dev.agentc.agentc"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
BIN_DIR="$HOME/.local/bin"
LOG_DIR="$HOME/Library/Logs/agentc"
DOMAIN="gui/$(id -u)"

WITH_DESKTOP=0
UNINSTALL=0
FORCE=0
PORT=""

bold() { printf '\033[1m%s\033[0m\n' "$*"; }
step() { printf '\n\033[1;34m==>\033[0m \033[1m%s\033[0m\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --desktop) WITH_DESKTOP=1 ;;
    --uninstall) UNINSTALL=1 ;;
    --force) FORCE=1 ;;
    --port) PORT="${2:?--port needs a value}"; shift ;;
    -h|--help) sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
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

# ------------------------------------------------- the page for share links
# A share link opens a page that the daemon carries inside its binary. The page is built with Node.js; a
# daemon built without it is whole except that it offers no share links.
step "Building the page that share links open"
if command -v npm >/dev/null 2>&1; then
  if { [[ -d "$REPO/desktop/node_modules" ]] || ( cd "$REPO/desktop" && npm ci --no-audit --no-fund ); } && "$REPO/scripts/build-share-page.sh"; then
    :
  else
    warn "the page could not be built: this daemon will not offer share links. Everything else works."
  fi
else
  echo "Node.js is not installed, so this daemon will not offer share links. Everything else works."
  echo "For share links: brew install node, and run this again."
fi

# ----------------------------------------------------------------- build
step "Building agentc"
BUILD_DIR="$(mktemp -d)"
trap 'rm -rf "$BUILD_DIR"' EXIT
VERSION="$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' "$REPO/desktop/package.json" | head -1)"
( cd "$REPO/daemon" && go build -trimpath -ldflags "-X main.version=${VERSION:-dev}" -o "$BUILD_DIR/agentc" . )
echo "built agentc ${VERSION:-dev} ($(uname -m))"

# ---------------------------------------------------------------- install
step "Installing agentc and its launchd service ($LABEL)"
# agentc puts itself and its links into ~/.local/bin, writes the launchd agent and (re)starts it. Before it
# restarts a daemon whose agents are at work it says what that would interrupt and asks; it ends with 3 when
# the answer is no (or there is nobody to ask), and has changed nothing then.
install_args=(install)
[[ -n "$PORT" ]] && install_args+=(--port "$PORT")
[[ $FORCE == 1 ]] && install_args+=(--force)
set +e
"$BUILD_DIR/agentc" "${install_args[@]}"
code=$?
set -e
if [[ $code -eq 3 ]]; then
  echo
  bold "Not upgraded: the running daemon was left as it is."
  exit 3
fi
[[ $code -eq 0 ]] || die "agentc install failed (see above, and $LOG_DIR/agentc.log)"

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

echo
bold "Agent Companion is installed."
echo "  Pair a phone or the desktop app:  agentc pair"
echo "  Status:                           agentc status"
echo "  Restart the daemon:               agentc install   (says first what a restart would interrupt)"
echo "  Logs:                             tail -f $LOG_DIR/agentc.log"
echo "  Uninstall:                        $REPO/install-mac.sh --uninstall"
[[ $WITH_DESKTOP == 1 ]] && echo "  Desktop app:                      open -a 'Agent Companion'"
exit 0
