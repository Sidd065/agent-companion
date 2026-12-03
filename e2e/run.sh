#!/usr/bin/env bash
set -euo pipefail

# Where systemd keeps the user's runtime files. It is not set in every shell (over ssh, for one), and macOS has
# no such directory at all.
if [[ -z "${XDG_RUNTIME_DIR:-}" && -d "/run/user/$(id -u)" ]]; then
  export XDG_RUNTIME_DIR="/run/user/$(id -u)"
fi
export PATH="$HOME/.local/bin:$HOME/.local/go/bin:$PATH"
if ! command -v go >/dev/null 2>&1; then
  echo "error: go is not on PATH (add your Go bin directory to PATH and run this again)" >&2
  exit 127
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Tier 4 talks to the real OpenRouter with the key in the repository root and so costs money. It runs only when
# asked for: `--tier 4`, or `--live` to add it to the other tiers. Plain `./run.sh` and `--all` run tiers 1, 2, 3
# and 5, which cost nothing.
MODE="all"
TIER=""
LIVE=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --all)
      MODE="all"
      shift
      ;;
    --live)
      MODE="all"
      LIVE=1
      shift
      ;;
    --tier)
      if [[ $# -lt 2 ]]; then
        echo "error: --tier requires an argument (1, 2, 3, 4, or 5)" >&2
        exit 2
      fi
      MODE="tier"
      TIER="$2"
      shift 2
      ;;
    --tier=*)
      MODE="tier"
      TIER="${1#--tier=}"
      shift
      ;;
    *)
      echo "error: unknown argument: $1 (supported: --all, --live, --tier 1|2|3|4|5)" >&2
      exit 2
      ;;
  esac
done

if [[ "$MODE" == "tier" ]]; then
  case "$TIER" in
    1|2|3|4|5) ;;
    *)
      echo "error: invalid tier '$TIER' (must be 1, 2, 3, 4, or 5)" >&2
      exit 2
      ;;
  esac
fi

# Short scratch root outside /tmp so CODEX_HOME is never in /tmp AND
# Unix domain sockets (agentc.sock, tmux.sock) stay well below 108 bytes.
SHORT_ID="$(printf %x "$(date +%s)" | tail -c 6)$$"
E2E_ROOT="$HOME/.cache/agce2e/$SHORT_ID"
mkdir -p "$E2E_ROOT/tmp"

cleanup() {
  set +eu
  if [[ -n "${E2E_ROOT:-}" && -d "$E2E_ROOT" ]]; then
    while IFS= read -r -d '' sock; do
      tmux -S "$sock" kill-server >/dev/null 2>&1 || true
    done < <(find "$E2E_ROOT" -name "tmux.sock" -print0 2>/dev/null || true)
    rm -rf "$E2E_ROOT"
    rmdir "$HOME/.cache/agce2e" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

export AGENTC_E2E_ROOT="$E2E_ROOT"
export TMPDIR="$E2E_ROOT/tmp"

cd "$SCRIPT_DIR"

# A plain string, not an array: the bash that macOS ships (3.2) takes an empty array under `set -u` for a
# variable that was never set.
RACE_FLAG=""
if [[ "${AGENTC_E2E_RACE:-0}" == "1" ]]; then
  RACE_FLAG="-race"
fi

run_tier() {
  local t="$1"
  local timeout_dur="6m"
  if [[ "$t" == "4" ]]; then
    timeout_dur="15m"
  elif [[ "$t" == "5" ]]; then
    timeout_dur="10m"
  fi
  echo "=== Running E2E Tier ${t} (timeout ${timeout_dur}) ==="
  if [[ "$t" == "4" ]]; then
    OPENROUTER_ITEST=1 go test $RACE_FLAG -count=1 -v -timeout "$timeout_dur" -run "^TestTier${t}_" .
  else
    go test $RACE_FLAG -count=1 -v -timeout "$timeout_dur" -run "^TestTier${t}_" .
  fi
}

if [[ "$MODE" == "tier" ]]; then
  run_tier "$TIER"
else
  TIERS=(1 2 3 5)
  if [[ "$LIVE" == "1" ]]; then
    TIERS=(1 2 3 4 5)
  fi
  STATUS=0
  for t in "${TIERS[@]}"; do
    if ! run_tier "$t"; then
      STATUS=1
    fi
  done
  exit "$STATUS"
fi
