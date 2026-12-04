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

**A computer's desktop** (the test daemon's desktop is a test screen: four coloured quarters, a square at the
pointer; `AGENTC_PHONE_DESKTOP=1920x1080@60 scripts/phone/daemon.sh start` has something move on it sixty
times a second)

- [ ] Terminals → Desktop: the picture appears; the line under the computer's name says H.264 and a rate.
      With the moving screen and Picture: Sharp, the rate stays above 50.
- [ ] Tap, double tap, long press (right button), drag (scrolls), two fingers apart (zooms; the menu offers
      the whole screen again). The hand icon switches to a touchpad: a drag moves the pointer, a tap clicks
      where it is.
- [ ] The keyboard icon: the keyboard comes up, the picture keeps its size and moves up, the bar of keys
      (Esc, Tab, Ctrl…) is right above the keyboard. Type; Ctrl from the bar and then a letter.
- [ ] A real keyboard and mouse, without having either: `scripts/phone/hid.py` makes both in the phone's
      kernel, so Android treats what they do as it treats USB devices (`adb shell input` does not).
      `scripts/phone/hid.py move:-3000,-3000 move:150,330 click:left click:right click:back click:forward wheel:1 key:a key:shift+a key:alt+tab key:esc`
      and then `tail` the daemon's `desktop-events.jsonl`: every button and key is there, in order, and the
      desktop is still on the screen (the mouse's Back button did not close it; Alt+Tab did not leave the
      app, on Android 16 QPR2 and later). The first time Esc is pressed, a Samsung phone asks whether Esc
      should be Back: Cancel.
- [ ] Leave with Back; `daemon.sh stop` while it is shown: "Connection lost. Reconnecting…", and it comes
      back by itself after `start`.

**On a tablet** (or with the phone's display size set small enough: 600 dp wide and up)

- [ ] The four sections are a rail at the left. Sessions, Files and Terminals keep their list on the left
      and open what is picked beside it; the picked row is marked; picking another replaces it; Back closes
      it. The line between the panes hides the list when tapped and resizes it when dragged.
- [ ] Turn the tablet: what is open stays open. A desktop has the whole window in both directions.

**Two devices** (a second phone or a tablet on the same computer: `adb -s <its serial> reverse tcp:19573
tcp:19573`, pair it too; `ANDROID_SERIAL` picks which one a script talks to)

- [ ] Open a session on one and type without sending. On the other, within two seconds, the session is
      first in the list under "Unsent", with "Draft:" and the beginning of what was typed.
- [ ] Open it there: the text is in the box. Type on: the first device's box follows, also with its
      keyboard up. Send from the second: the message is in the thread on both, both boxes are empty, and
      "Unsent" is gone from both lists.
- [ ] Notes (the note icon above the thread): they say "On all your devices, kept by …". What is typed
      on one device is on the other's row in the list and above its box ("Next: …").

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
