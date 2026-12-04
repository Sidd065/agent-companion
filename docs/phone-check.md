# Trying the phone app on a real phone

Ten minutes with a real phone before a release. The automated tests run the real screens against a real
daemon, but not on a phone: they have no on-screen keyboard, no status bar, no system text selection, no
notification shade and no first-ever start. The first time this was done (for 0.6.9) it found nine things
the tests had passed, among them a new user's folder picker opening empty.

The phone needs a USB cable and USB debugging, nothing else: `adb` carries the connection, and the daemon
used is a separate one that leaves the installed `agentc` alone.

## Set-up

```sh
scripts/phone/daemon.sh build           # agentc (with the page that share links open) and the test agent from this checkout
scripts/phone/daemon.sh start           # starts it; the phone's 127.0.0.1:19573 now leads to it
adb install -r android/app/build/outputs/apk/release/app-release.apk
scripts/phone/daemon.sh pair            # opens the pairing link on the phone: check the fingerprint, tap Pair
```

`Antigravity (agy)` and `Codex` are not there on purpose. `Claude Code` is a stand-in that answers
`Done: <prompt>` and understands `[background:<command>]`, `[schedule:<prompt>]` and `[subagent]` in a prompt.
`Fake ACP` is the test agent.

`scripts/phone/ui.py` reads and drives the screen from the computer (`ls`, `tap <label>`, `type <text>`,
`shot <name>`), which is how an agent does this check; by hand, just use the phone.

A copy of the app signed with another key (a debug build, a build from another machine) has to be
uninstalled first. Look at what it holds before doing that: uninstalling deletes its pairings.

## What to try

**First start** (do this one with nothing set up: it is what a new user sees)

- [ ] Pairing asks for confirmation and shows the computer's fingerprint.
- [ ] New session: a folder is already chosen (the home folder). *Change* lists its folders and
      *Use this folder* can be tapped.

**Terminal**

- [ ] Open a shell and print lines with links in them, one long enough to wrap. The status bar's clock can be
      read on the dark screen.
- [ ] Links (the chain icon): every link is listed whole. Copy one; the Paste key types all of it at the
      prompt. Tap one; the browser opens it.
- [ ] With the keyboard up: ⋮ → Select text. The keyboard goes away. Long-press a word, drag a handle over
      several lines, Copy, and paste it somewhere: wrapped lines come out whole.
- [ ] Long-press in the live terminal: Copy, Paste, *Select text…*, and the last one opens the same page.
- [ ] `scripts/phone/daemon.sh stop`: "Connection lost. Reconnecting… The program keeps running."
      `start`: the terminal is live again by itself and the program lost nothing.

**A thread**

- [ ] Send a prompt to Claude Code; send `Watch it [background:sleep 600] [schedule:Look again]`. The chips
      above the message box say *1 command running* and *1 scheduled prompt*; the Tasks tab lists both.
- [ ] `daemon.sh status` names the thread and what a restart would cut off.
- [ ] `daemon.sh stop`. The banner says what is wrong in plain words. Send a message: it is held.
      `daemon.sh start`: the message goes out by itself; the thread says what the restart cut off; the agent's
      next prompt starts with the note about it. The chips are gone: nothing of it runs any more.
- [ ] Give the thread work again, go to the phone's home screen, restart the daemon. A notification
      "Interrupted by a restart · …" arrives; tapping it opens the thread; the thread list marks it
      *Interrupted* until the next message.
- [ ] ⋮ → Hand off to another agent… with a first instruction: a new thread opens and gets it.
- [ ] ⋮ → Compact conversation asks first, then does it.
- [ ] Long-press a reply → Select text: long-press, drag, Copy.
- [ ] Search (the magnifier above the list) for a word that is in one session's name and was said in others:
      the named one is first, under *In the name*; then *In messages*, the newest first, each with who said
      it, when, and the place; what only a tool printed comes last. Closing the search brings the usual list back.

**Share links** (the phone's own browser is the guest: the test daemon's address is one only this phone reaches)

- [ ] In a thread: ⋮ → Share…. Type a name, with the keyboard up tap *Make link*: the keyboard goes away, the
      link is shown and is on the clipboard.
- [ ] Paste it into the browser's address bar. The session is there, without thinking and tool calls (they
      are counted), and a new message sent from the app appears in the browser as it is answered.
- [ ] Back in the app the link says *Opened once* and *Open in 1 browser now*. In the list, the session has
      the link sign by its name and *Shared · open in 1 browser* under it, also when the line is long.
- [ ] Make a second link: *Read and write*, *I look at each message first*. Open it in the browser and write
      something. In the app it stands above the message box, the list says *Message waiting*, and with the app
      in the background a notification arrives. *Send to the assistant*: it is in the conversation under the
      name on the link, and the browser says that it was sent on. Write another and *Discard* it.
- [ ] *Revoke* a link: the browser says that the link has ended. Host → Shared links lists what is left.

**The rest, briefly**

- [ ] Files: open a folder and a file. Host: the daemon's version and this phone under Paired devices.
- [ ] `adb logcat -b crash -d` is empty.

**An older daemon** (the phone is usually updated before the computers)

```sh
AGENTC_BIN=~/release-vX.Y.Z/agentc-linux-amd64 AGENTC_PHONE_ROOT=/tmp/agentc-phone-old AGENTC_PHONE_PORT=19574 \
  scripts/phone/daemon.sh start     # then: ... daemon.sh pair
```

- [ ] The second computer shows up; New session on it has a folder chosen; a terminal's Links lists every
      link (the wrapped ones marked as put together from rows) and Select text works.
- [ ] With both computers paired, start a session on one of them, close the app and open it again: the list
      of sessions starts with that newest session, whichever computer answered first. (The computers do not
      answer at the same moment; the one that answers second used to put its newer sessions above the screen.)

## Afterwards

```sh
scripts/phone/daemon.sh cleanup     # stops the daemon, removes its folder and the adb route
```

Remove the test computer in the app (Settings → Hosts & pairing), or uninstall the test build.
