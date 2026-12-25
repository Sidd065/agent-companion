# Agent Companion

Run and orchestrate coding agents across all your Linux and macOS computers from a **desktop workbench**
(Linux, macOS) and an **Android phone**. It supports **[Claude Code](https://claude.com/claude-code)**, **agy** (Google's
Antigravity CLI, including Gemini Enterprise login), **OpenAI Codex CLI**, and **any custom ACP (Agent
Client Protocol) agent**. Manage projects, isolated Git worktrees, per-turn checkpoints and diffs, GitHub
PRs & Issues, scripts, scheduled tasks, usage/cost telemetry, and real interactive terminals — across any
number of local or remote hosts, all end-to-end encrypted.

**[Download Linux Desktop (.deb)](https://github.com/Sidd065/agent-companion/releases/latest/download/agent-companion_0.6.18_amd64.deb)**
· **[Linux AppImage](https://github.com/Sidd065/agent-companion/releases/latest/download/Agent-Companion-0.6.18-x86_64.AppImage)**
· **[Android APK](https://github.com/Sidd065/agent-companion/releases/latest/download/agent-companion.apk)**
· [Releases](https://github.com/Sidd065/agent-companion/releases) · [Install](#install) · [macOS](#macos)

```
 Linux Desktop ──┬─ Unix socket (one-click local pair) / wss:// (Noise IK) ─▶ agentc (Go, Proto v2) ──┬─ claude -p     (stream-json)
  (Electron/React)│                                                                                    ├─ agy acp + LS  (Gemini Enterprise)
 Android app ────┴─ wss:// (Cloudflare tunnel / LAN, Noise IK) ─────────────▶                          ├─ codex exec    (OpenAI Codex CLI)
  (Kotlin/Compose)                                                                                     ├─ generic ACP   (any ACP CLI)
        ▲                                                                                              ├─ git/worktrees/checkpoints/gh PRs
        └────────────── Firebase Cloud Messaging (notifications) ◀─────────────────────────────────────┴─ tmux PTYs + cron scheduler + PSI
```

Each computer runs a small daemon, `agentc`, which drives the agents and reaches the phone through a
Cloudflare quick tunnel. You don't need port forwarding, a VPN or an account. The app shows the sessions
and terminals of all your computers together.

## Features

**Linux Desktop Workbench & Protocol v2**

- **Desktop app for Linux and macOS** (`desktop/`, Electron + React 19 + Tailwind v4 + `xterm.js`): packaged
  as `.deb` (with Ubuntu 24.04 `t64` fallback dependencies) and `.AppImage` for Linux, and as an app for
  macOS (Apple silicon and Intel) that follows the Mac's habits: shortcuts on ⌘, the menu bar, the Dock.
  Plus `agentc://` deep-link handling. Pair with your local `agentc` daemon in one click over its `0600` Unix socket, or
  paste any `agentc pair` link to manage multiple local and remote machines in one unified UI.
- **Projects**: register local folders, initialize new Git repos, or clone URLs / GitHub `owner/repo` slugs,
  with setup scripts that run for you. Remove one from the list when you are done with it (right-click it,
  or the × on its row): its folder, files and threads stay.
- **Per-Turn Hidden Git Checkpoints & Diff Review**: every agent turn automatically captures a non-destructive
  Git ref snapshot (`refs/agentc/checkpoints/<session>/<turn>`) using an ephemeral index (never touching your
  staging area). Inspect stacked or split turn/uncommitted/branch/staged diffs, drop inline review comments
  straight into the composer, or revert workspace files with one click (with a safety backup ref).
- **A developer workbench, when you want one** (Settings → General → Advanced, off by default): source
  control (stage, unstage, discard, commit with suggested messages, amend, fetch/pull/push with a guard on
  the default branch, branches, worktrees, stashes), GitHub pull requests, checks and issues, threads in a
  fresh isolated Git worktree, a browser preview and "Open in editor". Without it the app shows what you
  need to work with your agents: threads, what they changed, files and terminals.
- **Any Coding Agent + Handoff**: first-class drivers for Claude Code, Antigravity (`agy`), OpenAI
  Codex CLI, and any custom ACP CLI configured in Settings. **Hand off** a thread to another agent when one
  gets stuck or hits a limit: the new agent is given the latest turns in detail, your messages in full, the
  state of the folder (git branch, uncommitted files, recent commits), and the path of the previous
  agent's complete record so it can read more if it needs to.
- **Nothing you typed is lost, and it is on all your devices**: every thread keeps its own unsent message.
  It survives switching threads, opening other views and restarting the app, and its text is on your
  other devices as you type it: begun on the laptop, it is finished on the phone. Threads that hold one are
  listed first. A thread's notes are the same everywhere too. (The computer the thread runs on keeps both;
  attachments stay on the device they were added on.) The app reopens on the thread, panels and sizes you left.
- **A computer's desktop**: see and use the graphical desktop of a paired computer from the laptop app
  and from the phone or a tablet, with touch, an on-screen keyboard, or a keyboard and mouse plugged into
  the tablet. GNOME on Wayland and X11 sessions (Xfce, MATE, xrdp's…) are shown by the daemon itself; a
  Raspberry Pi's desktop through `wayvnc`; anything else through its own VNC server. A few GStreamer
  packages make it smooth video instead of still tiles: [what to install](#for-the-computers-desktop). See
  [docs/features.md](docs/features.md#a-computers-desktop).
- **Right-click anything**: a thread, a message, a code block, a link, a file, a terminal, a tab. The menu
  holds what can be done with it in the state it is in: pin, settle, fork or hand off a thread; copy a
  reply as written or as plain text, quote it, save it; paste a code block at the terminal prompt without
  running it; copy a file's path from the thread's folder; rename a terminal. They are the system's own
  menus, and nothing is only in a menu.
- **Behaves like a desktop app**: in a text field, right-click gives spelling suggestions (with a language
  choice), Copy and Paste. Escape closes the window in front. Links to web pages open in your browser; links to files (`docs/guide.md`, `src/app.ts:42`) open
  in the Files panel. Nothing can navigate the app window away. Rename a thread with `F2`, a double-click
  on its title, the pencil in the sidebar or `/rename`; export it as Markdown from the thread's `⋯` menu
  or `/export`.
- **Approvals are deliberate**: a request shows the whole command. Allow it with its button or
  `Ctrl+Shift+Enter`; a bare `Enter` never approves anything.
- **A dropped connection is visible and costs nothing**: when the laptop wakes up, the network changes or
  a daemon restarts, the app says that the connection is lost, when it tries again and when it is back. A
  message sent meanwhile is held and goes out by itself (or is given up with one click); a terminal
  attaches again with its program still running. The phone holds messages the same way. Back in the phone
  app after using another one, it checks its connections at once and remakes one the phone cut in a
  moment, without a "Reconnecting" banner for that moment; connections are kept for 5 minutes in the
  background.
- **The laptop app updates itself**: it looks for a newer release, and one click downloads it, checks it
  against the release's published checksums, installs it and offers to restart. Settings → About has the
  switch and a "Check now" button.
- **Read what the agent did, all of it**: a command's output is shown as the text it printed, with its
  exit code. Where a thread shows only part of a long output it says so, and one click shows or copies all
  of it. Pictures you attach show in your message; a click enlarges them.
- **See what runs in the background**: commands an agent left running (a dev server, a watch on a log),
  its subagents and the prompts it scheduled for itself are listed above the message box and in the
  Activity panel, with live output and a Stop button.
- **A restart never loses work silently**: agents run inside the daemon, so restarting it ends the turn
  they are in, the commands they left running in the background and the prompts they scheduled for
  themselves. `agentc install` says what a restart would interrupt and asks first; `agentc status` shows it
  at any time. After a restart each affected thread says what it lost and is marked **Interrupted** in the
  thread list, your devices get a notification naming the thread, and the agent is told with your next
  message so it can set things up again. A thread that holds a schedule is no longer closed for being idle.
- **Power Workbench**: inline `!command` shell execution right in the composer, `/btw` Side Chat tab, `@file`
  fuzzy mentions, `$skill` triggers, collapsible bottom `xterm.js` Terminal Drawer (`Ctrl+J`) over encrypted
  Noise streams (copy with `Ctrl+Shift+C` or just by selecting with the mouse, paste with `Ctrl+Shift+V`,
  `Shift+Insert` or a middle click; every other key, `Ctrl+W` included, goes to the shell), Command Palette
  (`Ctrl+K`), 6 built-in light/dark themes + color-blind diff palette +
  sanitized Custom CSS, customizable keybindings, 92-day Usage & Cost Dashboard (`Ctrl+U`), Cron/Interval
  Scheduled Tasks, and Linux Host Health / Memory PSI monitoring with stuck-process kill.


**Both agents**

- **Chat sessions** in any folder on any computer. Send text, photos and files; stop a turn; queue
  follow-ups or send them while the agent works. Switch model, effort and mode, and run slash commands.
- **Live transcript**: streaming answers and thinking, tool calls with diffs, plans, to-dos and usage.
  Markdown renders with highlighted code, tables and math (`$…$` as readable formulas).
  Long-press a message to copy it, select part of it, fork or rewind from it.
- **Approvals**: allow or deny tool calls (optionally with a comment), answer questions and approve plans,
  including straight from notifications. A command request shows the whole command, heredocs included,
  and edits show their diff.
- **Ongoing work**: background shells with live output, subagents with their transcripts, and Stop
  buttons for both. When the agent picks work back up by itself (a background task reported back), the
  session shows as working and you're notified when it's done.
- **Side questions** (`/btw`): ask about the conversation without adding to it, even while the agent works.
  Answers open full screen, with copyable code blocks and readable tables. You can select any part,
  share it, quote it into your next message or ask a follow-up. Answers wait for you if you leave.
- **Artifacts and plans**, rendered, with comments on any paragraph, list item (nested ones too) or code
  block: select text and pick Comment, or turn on commenting. Once you reply or approve, the review
  request clears. You can also comment on single lines in the diff viewer, with line wrapping a tap away,
  and review what the agent committed: the Changes screen lists the branch's commits (merges included)
  with their diffs, and which ones aren't pushed yet.
- **History**: every conversation on each computer, with fork, rewind (previewing what it undoes), rename,
  pin, archive, delete, export and per-file diffs.
- **Recently deleted**: a deleted thread can be restored for 30 days, with its transcript, notes,
  attachments and the agent's own files (a Claude transcript, Codex rollouts), from the toast's Undo,
  Settings → Recently Deleted on the laptop, the phone, or `agentc trash`. Deleting asks first, and says what
  goes with the thread: its notes, quoted, and its share links, which end (a restore doesn't bring them
  back). Antigravity keeps an agy thread's conversation until the 30 days are up, then deletes it.
- **Files**: browse, edit, upload, download, create, rename, move and delete files on any computer. An
  upload shows the file, a progress bar, how much of it at what speed and which of how many, with a Cancel
  button; it carries on when the connection drops for a while (switching apps, a network change) instead
  of failing. Pictures open at screen size and are loaded at full resolution when you zoom in.
- **Terminals**: a full terminal emulator for shells and the agents' own TUIs, with "needs you" status.
  Terminals keep running when you leave, and the laptop can attach to the same session (`claudr`, `agyr`).
  **Links** lists every link in the terminal whole, even when it wraps over several rows of a phone-sized
  screen, to open or copy. **Select text** shows the terminal's output as an ordinary page of text: select
  across as many lines as you like, copy or share, without new output cancelling the selection.
- **Hand off and compact** from the chat menu: hand a thread to another agent (or to a fresh thread of the
  same one) with the launch flags you use for that agent, or have the agent compact its conversation.
- **Share a session as a link**: show a session to someone who has not paired, in their browser, with
  nothing to install: to read along, or to write to it. You choose per link whether what they write waits
  for you to send it on or goes straight to the agent, whether they see only what was said or the whole
  thread, and how long the link is good for. Each link shows when it was last opened and in how many
  browsers it is open now, and one tap ends it. From a session's menu on the phone and on the laptop, or
  `agentc share` on the computer. [What its holder can and cannot do](docs/features.md#share-links).
- **Launch flags** per agent (skip permissions, model, effort, permission mode, extra folders, …), saved on
  the phone and reused for new sessions and terminals.
- **Commands**: the agent's own slash commands, plus `/status`, `/tasks`, `/btw`, `/model`, `/effort`,
  `/mode`, `/rewind`, `/fork`, `/handoff`, `/diff`, `/export` and more; for Claude Code also `/permissions` and
  `/memory`.

**Claude Code**

- **Permissions the way Claude asks**: its own options, including *always allow* rules such as
  `Bash(npm test:*)`, and the reason it gives. A comment on a denial reaches Claude as your instruction.
  With permissions bypassed, Claude Code still asks about a few things it keeps for a person (an `rm` on a
  variable that may be empty, a tool it doesn't know). As in Claude Code's own terminal, such a prompt is
  refused when no one answers it within 2 minutes: Claude is told why, uses the safe rewrite it is
  offered or goes on without that step, and the thread shows *Refused · no answer in 2 min*.
- **Questions** on a card with options, multi-select and *Other*. **Plans** on a card: approve with
  auto-accepted or manual edits, send them back with feedback, or comment on the plan file.
- **Steering**: messages sent while Claude works arrive mid-turn, as in the terminal.
- **Modes and effort**: ask, accept edits, plan, auto, don't ask and bypass, and effort from low to max.
  Every model Claude Code lists is available, and the app shows cost per turn, a context meter and the full
  `/context` breakdown.
- **Rewind** restores files from Claude's checkpoints as well as the conversation; **fork** branches at any
  message. Turns Claude starts on its own, when background agents report back, appear as they happen.
- **Your terminal sessions too**: conversations started with `claude` on the laptop are in the history.
  While one is open in a terminal, the phone follows it live; if that terminal is one of the app's, what
  you send from the chat is typed into it (otherwise fork it to continue). Sessions started from the
  phone show up in `claude --resume`.
- **MCP servers** (status, enable/disable, reconnect) and, on the Host screen, the Claude Code version,
  plan usage limits (5-hour and weekly), settings.json and `claude update`.
- **More than one Claude account on a computer** (for instance a personal and a work subscription): add one
  in Settings → Providers → Claude accounts on the laptop, or Manage → Claude Code on the phone. Each account
  keeps its own login and its own conversations in a folder of its own (`~/.claude-work`, given to Claude
  Code as `CLAUDE_CONFIG_DIR`), never the other's: the daemon's own Claude token and API keys stay with the
  default account. Claude Code keeps its user settings, MCP servers and plugins in that folder too, so a new
  account starts without the default one's (a project's own `.claude/` settings apply to both). Signing in runs Claude Code's own login on the computer; the app shows the page to open
  and takes the code that page gives. A thread runs as the account you start it with (pick
  *Claude Code · Work* as the agent), with that account's limits; its forks and terminals do too. To move
  work to the other account, hand it off. Removing an account leaves its folder on the computer.

## Install

### 1. On each computer

You need Linux with systemd (or macOS: see [below](#macos)), [`cloudflared`](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/),
`tmux`, and at least one agent: [Claude Code](https://claude.com/claude-code) (signed in) and/or `agy`.

```sh
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/Sidd065/agent-companion/releases/latest/download/agentc-linux-$arch"
curl -fsSL https://github.com/Sidd065/agent-companion/releases/latest/download/SHA256SUMS | sha256sum -c --ignore-missing
chmod +x "agentc-linux-$arch" && "./agentc-linux-$arch" install

agentc status                    # shows the tunnel URL once cloudflared is up
loginctl enable-linger "$USER"   # optional: keep agentc running while you're logged out
```

`install` copies the binary to `~/.local/bin/agentc`, adds the `claudr` and `agyr` helpers there, and starts
the `agentc` systemd user service. It needs `~/.local/bin` on your `PATH`.

Direct downloads: [agentc-linux-amd64](https://github.com/Sidd065/agent-companion/releases/latest/download/agentc-linux-amd64)
· [agentc-linux-arm64](https://github.com/Sidd065/agent-companion/releases/latest/download/agentc-linux-arm64)
· [SHA256SUMS](https://github.com/Sidd065/agent-companion/releases/latest/download/SHA256SUMS)

### For the computer's desktop

The apps can show a paired computer's graphical desktop (optional; `"desktop": false` switches it off).
What the daemon needs for it depends on the desktop:

| The computer's desktop | Needed to show it | For a moving picture (video) |
|---|---|---|
| GNOME on Wayland (Ubuntu's desktop, Fedora Workstation) | GStreamer's tools and its PipeWire plugin | H.264 (`x264enc`), else VP8 (`vp8enc`) |
| X11: Xfce, MATE, Cinnamon, KDE or i3 on X11, the sessions xrdp keeps | nothing | GStreamer's tools and H.264 or VP8 |
| wlroots: labwc (a Raspberry Pi), sway, wayfire | `wayvnc` | what wayvnc sends |
| Anything else with a VNC server or screen sharing of its own (a Mac, KDE on Wayland, x11vnc) | that server, named in [`desktopVnc`](#configuration) | what that server sends |

On Debian, Ubuntu and Raspberry Pi OS, everything for the best picture at once:

```sh
sudo apt install gstreamer1.0-tools gstreamer1.0-plugins-base gstreamer1.0-plugins-good \
                 gstreamer1.0-plugins-ugly gstreamer1.0-pipewire
```

- `gstreamer1.0-tools`, `-plugins-base` and `-pipewire` read GNOME's screen: without them a GNOME desktop
  is not shown at all (the app says what is missing).
- `gstreamer1.0-plugins-ugly` brings `x264enc`, for H.264 video: phones and tablets decode it in hardware,
  so it is the smoothest picture for the least data and battery. It is used whenever it is installed.
- `gstreamer1.0-plugins-good` brings `vp8enc`, for VP8 video when H.264 is not there (and the RTP parts
  both need).
- With neither, the picture comes as still tiles (JPEG): it works, but anything that moves is choppy and
  uses more data.

On Fedora: `sudo dnf install gstreamer1-plugins-base-tools pipewire-gstreamer gstreamer1-plugins-good`, and
`gstreamer1-plugins-ugly` from RPM Fusion for H.264. For a wlroots desktop, `sudo apt install wayvnc`
(Raspberry Pi OS has it already). The daemon looks for these once, when a desktop is first shown: after
installing them, restart it when no thread is at work (`systemctl --user restart agentc`, or
`agentc install`, which asks first).

### macOS

The daemon and the laptop app both run on macOS, on Apple silicon and Intel. The daemon is kept running by
launchd (a user agent, `dev.agentc.agentc`), which is what the systemd user service is on Linux, and
`agentc install` sets that up the same way on both.

**From a checkout of this repository** (needs [Homebrew](https://brew.sh) and the Xcode Command Line Tools):

```sh
./install-mac.sh             # build agentc and run `agentc install`
./install-mac.sh --desktop   # also build "Agent Companion.app" into /Applications (+ .dmg and .zip in desktop/release/)
./install-mac.sh --uninstall # remove the service, binaries and app (keeps config, keys and paired devices)
```

The script installs any missing `go`, `cloudflared` and `tmux` (and `node` for `--desktop`) with Homebrew.
Run it again to upgrade: the tunnel URL and paired devices are kept, and when the restart would interrupt
agents at work, it says which and asks first (`--force` goes ahead).

**From a release** (from 0.6.11 on; earlier releases have no macOS files):

```sh
arch=$(uname -m | sed 's/x86_64/amd64/')          # arm64 on Apple silicon
curl -fLO "https://github.com/Sidd065/agent-companion/releases/latest/download/agentc-darwin-$arch"
chmod +x "agentc-darwin-$arch" && "./agentc-darwin-$arch" install
```

and the app from `Agent-Companion-<version>-mac-<arch>.dmg`: open it and drag the app into Applications.
The app is not signed with an Apple Developer ID, so macOS asks before the first start of a downloaded
copy: open it once, then allow it under System Settings → Privacy & Security → "Open Anyway". Downloading
with `curl`, as above, does not mark a file as downloaded, so the daemon starts without that step.

Where things are on a Mac:

| | |
|---|---|
| The service | `~/Library/LaunchAgents/dev.agentc.agentc.plist`; `launchctl print gui/$(id -u)/dev.agentc.agentc` |
| Its log | `~/Library/Logs/agentc/agentc.log` |
| Restarting it | `agentc install` (asks first when agents are at work), or `launchctl kickstart -k gui/$(id -u)/dev.agentc.agentc` |
| Starting at login | automatic, for the user who installed it. Over ssh with nobody logged in at the Mac's screen, it runs until the Mac restarts: log in there once and run `agentc install` again |
| Shortcuts | on ⌘, shown as Mac menus show them. Control is left to text fields and the shell |
| Closing the window | Settings → General → "Keep running when the window is closed" leaves the app in the Dock, connected and notifying |
| Updates | the app replaces itself from Settings → About or the pill in its title bar, when it is in Applications (not run from the disk image) |

What is checked on a Mac, and how, is in [Tests](#tests).

### 2. On the phone

You need Android 9 or newer. On the phone, open
**[agent-companion.apk](https://github.com/Sidd065/agent-companion/releases/latest/download/agent-companion.apk)**
and install it. Android asks you to allow installs from your browser the first time.

### 3. Pair

On the computer:

```sh
agentc pair
```

In the app, tap **Scan QR code** (or **Hosts → Add host**) and scan the code. Check that the fingerprint in
the app matches the one printed under the QR code. Repeat on every computer you want to use.

### Notifications

While the app is open, notifications arrive over its encrypted connection. When it's closed, you have
two options:

- **Settings → Persistent connection** keeps a background connection open. It works with any build but
  uses more battery.
- **Push notifications** through Firebase Cloud Messaging. Each computer needs the service account key of
  the Firebase project the app was built with:
  1. Save the key as `~/.config/agentc/firebase-service-account.json` (mode 600).
  2. Restart the daemon: `systemctl --user restart agentc` (on macOS, `agentc install`).
  3. In the app, use **Settings → Send test**.

  The released APK uses the maintainer's Firebase project, so for push on your own computers,
  [build the app](#building-from-source) with your own Firebase project.

### Releasing

1. `scripts/release-check.sh --old-daemon <the previous release's agentc binary>` has to pass.
2. Set the new version (the `package.json` files, the phone's `build.gradle.kts`, the download links above)
   and commit as `feat(...): ...; vX.Y.Z`; tag `vX.Y.Z`.
3. Build: first `scripts/build-share-page.sh` (the page that share links open goes into the daemon's
   binary; `--packaged` below refuses a daemon without it), then the daemon for `amd64` and `arm64` with
   `-ldflags "-s -w -X main.version=X.Y.Z"`, the laptop app
   with `npm run package:linux`, the phone app with `./gradlew assembleRelease`. The macOS files need a Mac:
   the `macOS` workflow (GitHub Actions) builds them on the tagged commit and keeps them as its artifacts
   (`agentc-darwin-arm64`, `agentc-darwin-amd64`, and `Agent-Companion-X.Y.Z-mac-<arch>.dmg` and `.zip` for
   `arm64` and `x64`); `gh run download` fetches them. Publish everything with one `SHA256SUMS` file: the
   laptop app checks its update against it, on both systems.
4. Try the packaged files, not only the development build: `scripts/release-check.sh --packaged <the folder
   with the release's files>` checks them and runs the everyday-use tests against the laptop app from its
   `.deb` and its AppImage; the phone app goes on a real phone ([ten minutes, with a list](docs/phone-check.md)).
5. Upgrade the daemons with `agentc install`. It says what the restart would interrupt and asks first.

### Upgrading

Download the new `agentc-linux-*` (or `agentc-darwin-*`) binary and run `install` again. It upgrades in place and keeps the tunnel
URL and paired phones. The upgrade restarts the daemon: when that would interrupt threads at work, `install`
lists them and asks first (`--force` restarts anyway; run from a script it changes nothing and exits with
code 3). The laptop app updates itself from Settings → About or the pill in its title bar. Install the new
APK over the old one.

## Security

The daemon only listens on `127.0.0.1`. `cloudflared` publishes it at a random
`https://<words>.trycloudflare.com` URL. Anyone can reach that URL, so the daemon doesn't rely on keeping
it secret:

- **End-to-end encryption.** All traffic runs inside a [Noise](https://noiseprotocol.org) channel
  (`Noise_IK_25519_ChaChaPoly_SHA256`). Cloudflare only relays ciphertext; it never sees messages, file
  contents or terminal I/O.
- **Mutual authentication.** The daemon has a long-term identity key, and each phone has its own key per
  computer, wrapped by the Android Keystore. A connection succeeds only when the phone is paired and the
  daemon proves it holds its identity key. Anyone else's handshake fails.
- **One-time QR pairing.** `agentc pair` shows a QR code containing the tunnel URL, the daemon's public key
  and a one-time 256-bit secret. Pairing uses `Noise_IKpsk1`, so only someone holding the code can pair.
  The code works once, expires after 10 minutes, and is bound to the daemon key it names, which stops
  man-in-the-middle attacks. The secret is in the URL fragment, which browsers never send to servers.
- **Minimal public surface.** Every path returns 404 except the encrypted WebSocket endpoint, a pairing
  page that exists only while a code is open, and the page that share links open: one page, the same for
  every address under `/s/`, which holds nothing about any session and does not tell a link that exists
  from one that does not. Failed handshakes are throttled per client IP.
- **Share links.** A link (`https://<the computer's address>/s/<id>#<key>`) lets its holder into one
  session and nothing else. The key is the part after `#`, which a browser does not send to any server;
  the page and the daemon use it for the same kind of handshake as pairing (`Noise_IKpsk1`), so Cloudflare
  relays only ciphertext here too. What a link shows and allows is decided by the daemon, not by the page:
  through a link that shows what was said, thinking, tool calls, their output and file contents are never
  sent; no link can approve a tool call or a plan, run a command, attach a file, or reach another session,
  the files or a terminal. Anyone who has a link can use it until it runs out or is revoked
  (`agentc share revoke ID`, or in the apps), so hand it on the way you would a password. As with the
  pairing page, the page's code comes through the tunnel: whoever controls the tunnel's address could serve
  another page.
- **The desktop.** A computer's graphical desktop travels inside the same encrypted channel as everything
  else, to paired devices only: no port is opened for it, and the holder of a share link never gets it.
  Where it comes from a VNC server on the computer, the daemon connects to that server locally and signs
  in itself; a VNC password in the daemon's configuration never leaves the computer. A paired device can
  unlock a locked GNOME screen (the daemon locks it again when the last viewer has left), so a paired
  device is as good as a seat at the computer. `"desktop": false` switches all of it off.
- **Device management.** Run `agentc devices` / `agentc devices revoke ID`, or use **Host → Paired devices**
  in the app. Unpairing a phone also drops its push tokens and closes its connections.
- **Push privacy.** Push messages go through Google's FCM. With `"pushContent": "minimal"` they carry no
  conversation text.

## The tunnel URL

A quick tunnel's address is random and changes when `cloudflared` restarts, for example after a reboot.
agentc adopts its running cloudflared again when the daemon restarts, so upgrades and
`systemctl --user restart agentc` keep the URL. When the URL does change, the daemon pushes the new address
to paired phones (this needs push notifications), and you can always re-scan `agentc pair` on a paired phone
to update it.

### Static Cloudflare Tunnels (with Free Quick-Tunnel Fallback)

If you have a domain on Cloudflare (for example `jdlf.cc`) and an API token in `~/.cloudflare_creds`
(`CLOUDFLARE_API_TOKEN` + optional `CLOUDFLARE_ACCOUNT_ID`), configure static named tunnels directly in `agentc`:

```sh
agentc tunnel auth --domain jdlf.cc
# or with an explicit creds path / custom subdomain:
agentc tunnel auth --creds-file ~/.cloudflare_creds --hostname agentc-box.jdlf.cc
```

`agentc` provisions a dedicated named tunnel (`agentc-<host>-<id>`) and manages **only** its own scoped
`CNAME` (`agentc-<host>.jdlf.cc`), leaving the rest of your domain and other tunnels untouched. If static
auth is not configured or temporarily unreachable, `agentc` automatically falls back to a free
`trycloudflare.com` quick tunnel (unless `--no-fallback` is set).

To bring your own external reverse proxy or LAN address instead, set `"publicUrl"` and `"tunnel": "none"`, or
pair over LAN with `agentc pair --url http://192.168.1.5:9473` (plain `http://` is still end-to-end encrypted).

agentc watches the tunnel's connections to Cloudflare, not only that `cloudflared` runs: `agentc status` says
"no connection to Cloudflare since …" when it has none. Where the computer's network lets TCP through but not
cloudflared's QUIC (UDP) — a VPN, a Tailscale exit node, some firewalls — agentc starts `cloudflared` again over
HTTP/2 after a minute without a connection, and keeps it on HTTP/2.

## Commands

```
agentc install [--port N] [--force]
                               install the binary, claudr/agyr and the service that keeps it running
                               (systemd on Linux, launchd on macOS); asks before a restart that would
                               interrupt threads at work (--force: restart anyway)
agentc pair [--url URL]        QR code for pairing a phone (one-time, 10 minutes)
agentc status                  daemon, tunnel URL, sessions, push, paired devices, and what a restart
                               would interrupt right now
agentc devices [revoke ID]     list or unpair devices
agentc share SESSION [--send ask|direct] [--show all] [--for NAME] [--ttl 7d]
                               a link that shows a session (its id, or part of its name) in a browser to
                               someone who is not paired: to read, or with --send to write to it (ask: each
                               message waits for you; direct: it goes to the agent)
agentc share list|revoke ID    the links there are, or end one
agentc trash                   deleted threads, which can be restored for 30 days
agentc trash restore ID | purge ID|--all
                               put one back, or delete it (or all of them) for good
agentc tunnel stop             stop the tunnel (a new one, with a new URL, starts within ~15 s)
agentc term ls|attach|kill     shared terminals
claudr [claude args…]          Claude Code in a shared terminal the phone can see (--safe drops skip-permissions)
agyr [agy args…]               agy in a shared terminal the phone can see (--safe drops skip-permissions)
```

## Configuration

`~/.config/agentc/config.json`:

| Key | Default | Meaning |
|---|---|---|
| `port` | `9473` | Local port (`127.0.0.1:9473`). The tunnel metrics port is `port+1`. |
| `listen` | `127.0.0.1:<port>` | Listen address |
| `tunnel` | `"quick"` | `"quick"` runs a Cloudflare quick tunnel; `"none"` uses `publicUrl` |
| `publicUrl` | — | The URL to advertise when you bring your own tunnel or proxy |
| `cloudflared` | `cloudflared` | Path to the cloudflared binary |
| `idleHibernateMinutes` | `30` | Stop an idle session's agent process; it resumes on the next message |
| `maxLive` | `8` | Maximum number of running agent processes |
| `defaultSkipPermissions` | `true` | Used only when a client doesn't send its own flags |
| `claudePath` | `~/.local/bin/claude` or `claude` on `PATH` | The Claude Code executable |
| `claudrArgs` | `["--dangerously-skip-permissions"]` | Default flags for `claudr` |
| `agyrArgs` | `["--dangerously-skip-permissions"]` | Default flags for `agyr` |
| `pushContent` | `"full"` | `"minimal"` keeps conversation text out of push messages |
| `desktop` | `true` | `false` keeps the computer's graphical desktop to itself: the apps are not offered it |
| `desktopVnc` | — | A VNC server or screen sharing on this computer to show as its desktop, for where the daemon cannot show the desktop itself: `{"address": "127.0.0.1:5900", "password": "…", "name": "…"}`. `address` may be `unix:/path/to/socket`; `password` and `name` are optional. |
| `firebaseServiceAccount` | `~/.config/agentc/firebase-service-account.json` | FCM service account key |

State lives in `~/.local/state/agentc/`: the host key (`identity.json`), paired devices (`devices.json`),
logs, and per-session agent logs.

## Building from source

You need Go (see `daemon/go.mod`), Node.js 22+ (for the desktop app), and JDK 17 + Android SDK (for Android).

```sh
# 1. Go daemon. The first line builds the page that share links open, which the daemon carries inside its
#    binary; a daemon built without it works and offers no share links.
(cd desktop && npm ci) && scripts/build-share-page.sh
cd daemon && go build -o agentc . && ./agentc install

# 2. Desktop app: .deb + .AppImage on Linux, the app + .dmg + .zip on a Mac (in desktop/release/)
cd desktop && npm ci && npm run package:linux      # on a Mac: npm run package:mac

# 3. Android App
cd android && ./gradlew assembleRelease   # app/build/outputs/apk/release/app-release.apk
```

Release APKs are signed with the build machine's debug key, which is fine for sideloading. To ship under
your own key, set a release `signingConfig`.

**Your own Firebase project (for push):**

1. Create a Firebase project with an Android app for the package `io.github.sidd065.agentcompanion`.
2. Replace `android/app/google-services.json` with that project's file.
3. Run `python3 android/tools/gen_google_services.py`.
4. Build the app.
5. Save the project's service account key (*Project settings → Service accounts → Generate new private
   key*) on each computer as described under [Notifications](#notifications).

### Tests

```sh
scripts/release-check.sh            # everything a release has to pass, one after the other (about 15 minutes)
scripts/release-check.sh --quick    # the everyday-use tests only (about 5 minutes)
scripts/release-check.sh --packaged DIR   # the files of a release: checksums, versions, the packaged laptop app
```

The same, by part:

```sh
cd daemon
go vet ./... && go test ./...                       # unit tests; nothing here needs a network or a key
cd ../e2e && ./run.sh                               # a real daemon driven end to end (tiers 1, 2, 3 and 5)

cd desktop
npm run typecheck && npm test                       # types and unit tests
npm run build && xvfb-run -a npm run test:e2e       # the real app against real daemons it starts itself

cd android
./gradlew testDebugUnitTest                         # unit tests and the real screens against a real daemon
```

**On a Mac.** Nobody who works on this has one at hand, so the macOS side is built and tested on GitHub's
Mac machines by `.github/workflows/macos.yml`, on Apple silicon and on Intel, on every push to `main` and on
pull requests: the
daemon's unit and end-to-end tests; `scripts/mac-service-check.sh`, which installs the daemon as a real
launchd service and takes it through an upgrade, a crash and a stop; the laptop app's unit and end-to-end
tests; and then the packaged app (its signature, everyday use, the right-click menus, and
`e2e/update-mac.spec.ts`, in which it really replaces itself with a release it downloaded). The tests that
press real keys with `xdotool` are Linux-only and are skipped there. What no machine can check is in
[docs/features.md](docs/features.md#macos).

Share links are tested from both ends: the daemon's own tests connect as the holder of a link does and
check what gets through and what does not (`daemon/internal/server/share_test.go`); `e2e/share-page.spec.ts`
makes links in the real laptop app and opens them in Chrome; the phone's screen tests make, watch and end
them against a real daemon.

The tests start their own daemons with stand-in agents and never touch a daemon that is running. Three sets
talk to real services and run only when asked for: `./run.sh --tier 4` and `OPENROUTER_ITEST=1 go test
./internal/server -run Live` use the OpenRouter key in `.open_router_api_key` (they cost money), and
`CLAUDE_ITEST=1 go test ./internal/claude -run Live` drives a real `claude`.

What each app can do, side by side, is kept in [docs/features.md](docs/features.md). A change that adds or
removes something a user can do updates that list in the same commit.

### Layout

- `daemon/internal/`:
  - `secure`: Noise transport, pairing and the device registry.
  - `tunnel`: cloudflared.
  - `procinfo`: what the daemon asks about processes and the machine (from `/proc` on Linux, from sysctl
    and `ps` on macOS); `nettrust`: `SSL_CERT_FILE` on macOS.
  - `server`: RPC and terminals over the secure channel, the pairing page, and share links (`share.go`: what
    the holder of a link may ask for).
  - `shareweb`: the page that share links open, carried inside the binary (built into `page/` by
    `scripts/build-share-page.sh`).
  - `core`: sessions, transcripts, live tasks, subagents, artifacts and comments.
  - `claude`: the Claude Code stream-json driver behind an in-process ACP adapter, plus history, replay and
    checkpoints.
  - `acp`, `agyproc` and `lsapi`: agy.
  - `codex`, `acpproc`, `agycli` and `providers`: Codex, any other ACP agent, agy's own settings, and the
    agents configured in Settings.
  - `desktop`: a computer's desktop: GNOME through PipeWire, X11, `wayvnc` and other VNC servers; video
    through GStreamer, or tiles.
  - `projects`, `scripts`, `checkpoints`, `gitops` and `github`: projects and their scripts, per-turn
    checkpoints, git and pull requests.
  - `scheduler` and `usage`: scheduled prompts, and what each turn cost.
  - `term`: tmux.
  - `fsops`, `push` (FCM) and `qrterm`.
- `desktop/`:
  - `packages/protocol`: Go-generated (`daemon/cmd/protogen`) TypeScript v2 protocol contracts & shared Noise vectors.
  - `packages/client-core`: Pure TypeScript Noise_IK / Noise_IKpsk1 crypto, pairing, RPC, `HostSupervisor` reconnect, `TerminalStream`, and transcript reducer.
  - `packages/desktop-main`: Sandboxed Electron main/preload shell, local daemon Unix socket auto-detect/pair, `agentc://` deep links, the system's menus (application menu, right-click menus), tray & notifications, self-update.
  - `packages/web`: React 19 + Tailwind v4 + `xterm.js` workbench UI (chat, diffs, files, git, PRs, side chat, usage, schedules, settings). `src/menus/` holds what each right-click menu offers, one plain function per kind of thing. `src/share/` (entry `share.html`) is the page that share links open: the thread view of the app, without the app.
  - `e2e/` & `packaging/`: Real-Electron Playwright E2E suite (hermetic daemon + `fakeacp`) and the packagers: Linux `.deb`/`.AppImage`, macOS app/`.dmg`/`.zip`.
- `android/app`:
  - `net/`: the Noise client, secure socket and RPC.
  - `core/`: models, pairing and Keystore-wrapped keys.
  - `desktop/`: a computer's desktop (its stream, and the keys typed into it).
  - `service/`: the background connection and notifications.
  - `ui/`: Compose screens (the phone layout, and the tablet's from 600 dp).
- `android/terminal`: Termux's `terminal-emulator` and `terminal-view` (Apache License 2.0), adapted to a
  remote PTY.

## Notes

Agent Companion is an independent project and is not affiliated with Anthropic or Google. Claude Code is
Anthropic's; agy (Antigravity) is Google's.
