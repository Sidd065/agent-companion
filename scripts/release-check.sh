#!/usr/bin/env bash
# What a release has to pass.
#
# The apps and the daemon are released together, and each has broken the others before without anyone
# noticing until a user did. This runs the tests that stand for everyday use of all three, one after the other
# (the laptop's end-to-end tests and the phone's screen tests need the machine to themselves), and says at the
# end what passed. Nothing here costs money or touches a running daemon: every test starts its own.
#
#   scripts/release-check.sh                 everything (about 15 minutes)
#   scripts/release-check.sh --quick         the everyday-use tests only (about 5 minutes)
#   scripts/release-check.sh --old-daemon ~/release-v0.6.6/agentc-linux-amd64
#                                            also run the phone app against the previous release's daemon
#   scripts/release-check.sh --packaged ~/release-v0.6.9
#                                            only the files of a release, as they will be downloaded: checksums,
#                                            one version everywhere, the phone app's signing key, and the
#                                            everyday-use tests against the laptop app from its .deb and from its
#                                            AppImage with the agentc binary beside them (about 5 minutes).
#                                            The macOS files (built by the macOS workflow, see the README) have
#                                            to be there too, in the same version; they are tested on a Mac by
#                                            that workflow, not here.
#   scripts/release-check.sh --packaged DIR --without-macos
#                                            for a release that deliberately has no macOS files
#
# Needs: go, node and npm (with the desktop workspace's packages installed: npm ci in desktop/), xvfb-run, a JDK
# and the Android SDK (ANDROID_HOME), tmux, git; --packaged also dpkg-deb and unzip.
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
QUICK=0
OLD_DAEMON=""
PACKAGED=""
WITHOUT_MACOS=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --quick) QUICK=1; shift ;;
    --old-daemon) OLD_DAEMON="${2:-}"; shift 2 ;;
    --packaged) PACKAGED="${2:-}"; shift 2 ;;
    --without-macos) WITHOUT_MACOS=1; shift ;;
    -h|--help) sed -n '2,25p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown argument: $1 (see --help)" >&2; exit 2 ;;
  esac
done

for tool in go node npm xvfb-run tmux git; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing: $tool is not on PATH" >&2; exit 2; }
done
[[ -n "${ANDROID_HOME:-}" && -d "$ANDROID_HOME" ]] || { echo "missing: ANDROID_HOME does not point to the Android SDK" >&2; exit 2; }
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"

LOGS="$(mktemp -d "${TMPDIR:-/tmp}/agentc-release-check.XXXXXX")"
NAMES=()
RESULTS=()
FAILED=0

# step <name> <log file name> <directory under the repository> <command...>
step() {
  local name="$1" log="$LOGS/$2.log" dir="$ROOT/$3"
  shift 3
  printf '%-58s ' "$name"
  local started=$SECONDS
  if (cd "$dir" && "$@") >"$log" 2>&1; then
    printf 'ok      %4ds\n' $((SECONDS - started))
    RESULTS+=("ok")
  else
    printf 'FAILED  %4ds   see %s\n' $((SECONDS - started)) "$log"
    RESULTS+=("FAILED")
    FAILED=1
  fi
  NAMES+=("$name")
}

finish() {
  echo
  if [[ "$FAILED" == "0" ]]; then
    echo "All ${#NAMES[@]} steps passed."
    if [[ -z "$PACKAGED" ]]; then
      [[ -z "$OLD_DAEMON" ]] && echo "Not run: the phone app against the previous release's daemon (--old-daemon PATH)."
      [[ "$QUICK" == "1" ]] && echo "This was the quick set. Run without --quick before tagging a release."
    fi
    rm -rf "$LOGS"
    exit 0
  fi
  echo "Some steps failed:"
  for i in "${!NAMES[@]}"; do
    [[ "${RESULTS[$i]}" == "FAILED" ]] && echo "  - ${NAMES[$i]}"
  done
  echo "Logs: $LOGS"
  exit 1
}

# --- the files of a release, as they will be downloaded ---
# Every released phone app has been signed with this key. A build signed with another one cannot be installed
# over the app people have.
APK_KEY_SHA256="9839c92cc6ebbfe525e079f4cd70fdd26693b9b7bdd4095e9f6b73a36a84c5e7"
# The laptop tests that stand for everyday use and do not depend on a made-up version or release.
# share-page: the released daemon serves the page that share links open, to a real browser.
PACKAGED_SPECS=(e2e/everyday-use.spec.ts e2e/connection.spec.ts e2e/restart.spec.ts e2e/reading-output.spec.ts e2e/activity.spec.ts e2e/advanced.spec.ts e2e/share-page.spec.ts)

# A daemon carries the page that share links open inside its binary (scripts/build-share-page.sh, before go
# build). One built without it works, and silently offers no share links. This line of the page's document is
# in the binary exactly when the page is.
has_share_page() { # <a daemon binary>
  grep -a -q -F 'name="agentc-host-key"' "$1"
}

packaged_files() {
  local v; v="$("$PACKAGED/agentc-linux-amd64" version | sed 's/^agentc //')"
  echo "version of agentc-linux-amd64: $v"
  local f missing=0
  for f in agentc-linux-amd64 agentc-linux-arm64 "agent-companion_${v}_amd64.deb" "Agent-Companion-${v}-x86_64.AppImage" "agent-companion-${v}.apk" agent-companion.apk SHA256SUMS; do
    [[ -f "$PACKAGED/$f" ]] || { echo "missing: $f"; missing=1; }
    [[ "$f" == SHA256SUMS ]] || grep -q "  $f\$" "$PACKAGED/SHA256SUMS" || { echo "not in SHA256SUMS: $f"; missing=1; }
  done
  # The macOS side: the daemon and the laptop app for both kinds of Mac. A release without them is a decision
  # (--without-macos), not something to slip through: the Mac app looks for its update by exactly these names.
  local mac_files=(agentc-darwin-arm64 agentc-darwin-amd64 "Agent-Companion-${v}-mac-arm64.dmg" "Agent-Companion-${v}-mac-arm64.zip" "Agent-Companion-${v}-mac-x64.dmg" "Agent-Companion-${v}-mac-x64.zip")
  if [[ "$WITHOUT_MACOS" == "1" ]]; then
    echo "macOS files: left out on request (--without-macos)"
  else
    for f in "${mac_files[@]}"; do
      [[ -f "$PACKAGED/$f" ]] || { echo "missing: $f (from the macOS workflow's artifacts; --without-macos for a release that has none)"; missing=1; }
      grep -q "  $f\$" "$PACKAGED/SHA256SUMS" || { echo "not in SHA256SUMS: $f"; missing=1; }
    done
  fi
  [[ "$missing" == "0" ]] || return 1
  (cd "$PACKAGED" && sha256sum -c SHA256SUMS) || return 1
  local daemons=(agentc-linux-amd64 agentc-linux-arm64)
  [[ "$WITHOUT_MACOS" == "1" ]] || daemons+=(agentc-darwin-arm64 agentc-darwin-amd64)
  for f in "${daemons[@]}"; do
    has_share_page "$PACKAGED/$f" || { echo "$f was built without the page that share links open (scripts/build-share-page.sh before go build)"; return 1; }
  done
  echo "every daemon carries the page that share links open"
  if [[ "$WITHOUT_MACOS" != "1" ]]; then
    file "$PACKAGED/agentc-darwin-arm64" | grep -q "Mach-O.*arm64" || { echo "agentc-darwin-arm64 is not a program for Apple silicon"; return 1; }
    file "$PACKAGED/agentc-darwin-amd64" | grep -q "Mach-O.*x86_64" || { echo "agentc-darwin-amd64 is not a program for an Intel Mac"; return 1; }
    local arch got
    for arch in arm64 amd64; do
      grep -a -q -F "$v" "$PACKAGED/agentc-darwin-$arch" || { echo "agentc-darwin-$arch does not carry version $v"; return 1; }
    done
    # The app inside each archive must say the release's version: the running app refuses an update that does not.
    for arch in arm64 x64; do
      got="$(unzip -p "$PACKAGED/Agent-Companion-${v}-mac-${arch}.zip" 'Agent Companion.app/Contents/Info.plist' 2>/dev/null | tr -d '\n' | sed -n 's/.*<key>CFBundleShortVersionString<\/key>[[:space:]]*<string>\([^<]*\)<\/string>.*/\1/p')"
      [[ "$got" == "$v" ]] || { echo "the Mac app for $arch says version '$got', not $v"; return 1; }
    done
    echo "macOS: the daemon and the app for Apple silicon and Intel, version $v"
  fi
  # One version everywhere.
  [[ "$(dpkg-deb -f "$PACKAGED/agent-companion_${v}_amd64.deb" Version)" == "$v" ]] || { echo "the .deb says version $(dpkg-deb -f "$PACKAGED/agent-companion_${v}_amd64.deb" Version)"; return 1; }
  file "$PACKAGED/agentc-linux-arm64" | grep -q aarch64 || { echo "agentc-linux-arm64 is not an arm64 program"; return 1; }
  grep -a -q -F "$v" "$PACKAGED/agentc-linux-arm64" || { echo "agentc-linux-arm64 does not carry version $v"; return 1; }
  cmp -s "$PACKAGED/agent-companion-${v}.apk" "$PACKAGED/agent-companion.apk" || { echo "agent-companion.apk is not the ${v} app"; return 1; }
  local tools; tools="$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)"
  local badge; badge="$("$tools/aapt2" dump badging "$PACKAGED/agent-companion.apk" | head -1)"
  [[ "$badge" == *"versionName='$v'"* ]] || { echo "the phone app says: $badge"; return 1; }
  local key; key="$("$tools/apksigner" verify --print-certs "$PACKAGED/agent-companion.apk" 2>/dev/null | sed -n 's/.*certificate SHA-256 digest: //p' | head -1)"
  [[ "$key" == "$APK_KEY_SHA256" ]] || { echo "the phone app is signed with another key: $key"; return 1; }
  echo "one version ($v) in all files; the phone app is signed with the release key"
}

packaged_app() { # <the app's executable>
  [[ -x "$1" ]] || { echo "no executable at $1"; return 1; }
  AGENTC_E2E_APP="$1" AGENTC_E2E_DAEMON="$PACKAGED/agentc-linux-amd64" AGENTC_E2E_VERSION="$V" xvfb-run -a npx playwright test "${PACKAGED_SPECS[@]}"
}
packaged_deb() {
  dpkg-deb -x "$PACKAGED/agent-companion_${V}_amd64.deb" "$UNPACKED/deb" || return 1
  packaged_app "$(find "$UNPACKED/deb" -type f -name agent-companion -perm -u+x | head -1)"
}
packaged_appimage() {
  (cd "$UNPACKED" && "$PACKAGED/Agent-Companion-${V}-x86_64.AppImage" --appimage-extract >/dev/null) || return 1
  packaged_app "$UNPACKED/squashfs-root/agent-companion"
}

if [[ -n "$PACKAGED" ]]; then
  PACKAGED="$(cd "${PACKAGED/#\~/$HOME}" 2>/dev/null && pwd)" || { echo "--packaged: not a folder" >&2; exit 2; }
  [[ -x "$PACKAGED/agentc-linux-amd64" ]] || { echo "--packaged: no agentc-linux-amd64 in $PACKAGED" >&2; exit 2; }
  command -v dpkg-deb >/dev/null 2>&1 || { echo "missing: dpkg-deb is not on PATH" >&2; exit 2; }
  V="$("$PACKAGED/agentc-linux-amd64" version | sed 's/^agentc //')"
  UNPACKED="$(mktemp -d "$HOME/.cache/agentc-packaged.XXXXXX")"
  echo "Release files in $PACKAGED (agentc $V) — logs in $LOGS"
  echo
  step "files: all there, checksums, one version, signing key" files . packaged_files
  # The test agents are built from this checkout; a daemon built here earlier must not be picked up instead.
  rm -rf "$ROOT/desktop/e2e/.bin"
  step "laptop app from the .deb: everyday use" packaged-deb desktop packaged_deb
  step "laptop app from the AppImage: everyday use" packaged-appimage desktop packaged_appimage
  rm -rf "$UNPACKED"
  finish
fi

echo "Release check for $(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo '?') — logs in $LOGS"
echo

# --- the daemon ---
step "daemon: go vet" go-vet daemon go vet ./...
step "daemon: unit tests" go-test daemon go test ./... -count=1
if [[ "$QUICK" == "1" ]]; then
  step "daemon: restart end to end (tier 3)" e2e-tier3 e2e ./run.sh --tier 3
else
  step "daemon: end to end, tiers 1, 2, 3 and 5" e2e-all e2e ./run.sh --all
fi

# --- the laptop app ---
step "laptop: types" laptop-types desktop npm run typecheck
step "laptop: unit tests" laptop-unit desktop npm test
step "laptop: build" laptop-build desktop npm run build
# The page that share links open, as the daemons of a release carry it. (The end-to-end tests below would build
# it themselves when it is missing or stale; here a page that does not build is a failure of its own.)
step "share page: build, into the daemon's sources" share-page . scripts/build-share-page.sh
# A daemon built before the Go sources changed must not be reused.
rm -rf "$ROOT/desktop/e2e/.bin"
if [[ "$QUICK" == "1" ]]; then
  step "laptop: everyday use, in the real app" laptop-e2e desktop xvfb-run -a npx playwright test \
    e2e/everyday-use.spec.ts e2e/across-devices.spec.ts e2e/connection.spec.ts e2e/restart.spec.ts e2e/reading-output.spec.ts e2e/activity.spec.ts e2e/advanced.spec.ts e2e/update.spec.ts
else
  step "laptop: all end-to-end tests, in the real app" laptop-e2e desktop xvfb-run -a npx playwright test
fi

# --- the phone app ---
# "--rerun": Gradle does not run tests again when their own sources did not change; it takes the earlier result
# from its cache. These tests build the daemon and run against it, and Gradle does not know the daemon: after a
# change to the daemon alone it reported the step as passed in 17 seconds without running a single test.
phone_tests=(./gradlew --no-daemon testDebugUnitTest --rerun)
if [[ "$QUICK" == "1" ]]; then
  phone_tests+=(--tests '*Phase2PhoneTest*' --tests '*Phase3PhoneTest*' --tests '*AcrossDevicesPhoneTest*' --tests '*TermLinksTest*')
fi
if [[ -n "$OLD_DAEMON" ]]; then
  [[ -x "${OLD_DAEMON/#\~/$HOME}" ]] || { echo "--old-daemon: $OLD_DAEMON is not an executable file" >&2; exit 2; }
  export AGENTC_OLD_DAEMON_BIN="${OLD_DAEMON/#\~/$HOME}"
  step "phone: unit and screen tests, also against the old daemon" phone android "${phone_tests[@]}"
else
  step "phone: unit and screen tests" phone android "${phone_tests[@]}"
fi

finish
