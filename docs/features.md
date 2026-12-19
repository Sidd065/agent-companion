# What each app can do

One list for both apps. The phone app and the laptop app talk to the same daemon and are meant to offer the
same things. They were built at different times and had drifted apart: a feature added to one was not added to
the other, and nobody noticed until it was missed.

**Rule:** a change that adds or removes something a user can do updates this list in the same commit. A row
with one side empty is either work to be done or a decision, and the note says which.

✓ is there · — is not there · the note says what is different or why.

"Laptop" is the desktop app, on Linux and on macOS: one program, the same features on both. Where the two
differ it is in how a thing is done, not whether (see [macOS](#macos)).

## A thread

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Start a thread: agent, folder, model, permission mode | ✓ | ✓ | |
| A thread of thousands of items opens at once | ✓ | ✓ | Phone (with agentc 0.6.12): the latest 400 items (at most about 4 MB) come first, and the part before each time the conversation is scrolled up to it. Laptop: the whole thread. |
| A Codex thread that looks at many screenshots keeps going | ✓ | ✓ | Through OpenRouter (agentc 0.6.13): a request that would pass 18 MB (Google AI Studio takes at most 20) leaves out the oldest images, with a note naming each file; the newest stay. |
| Send a message while the agent works (queue it, or steer the turn) | ✓ | ✓ | |
| Stop the turn | ✓ | ✓ | |
| Keep what you typed, per thread, until you send it | ✓ | ✓ | On all your devices: begun on one, it is there on the others to go on with, as it is typed. The thread's computer keeps the text (a daemon after 0.6.9; with an older one it stays on the device it was typed on). Files you attached stay on the device you attached them on, and so does the message for a thread that is not started yet. |
| See first the threads that hold a message you have not sent | ✓ | ✓ | Under "Unsent", at the top of the list of threads, the one written in last first, with the beginning of the message. The thread you are writing in stays where it is until you leave it. |
| Attach files and pictures | ✓ | ✓ | Laptop also by paste and by dropping on the window. |
| See the pictures you attached in your message | ✓ | ✓ | |
| Rename a thread | ✓ | ✓ | |
| Export a thread as Markdown | ✓ | ✓ | |
| Fork from a message, rewind to a message | ✓ | ✓ | |
| Hand the work off to another agent | ✓ | ✓ | |
| Show a thread to someone who is not paired, in their browser: to read, or to write to it | ✓ | ✓ | A link: see [Share links](#share-links). Offered for a computer whose daemon has them (after 0.6.9). |
| Compact the conversation | ✓ | ✓ | |
| Ask a side question (`/btw`) | ✓ | ✓ | |
| Search threads and what was said in them | ✓ | ✓ | The best match first, on both: see [What a search puts first](#what-a-search-puts-first). The laptop's command palette lists threads the same way. |
| Notes on a thread | ✓ | ✓ | The same on all your devices, kept by the thread's computer (a daemon after 0.6.9; with an older one they stay on the device). The agent sees them only when you put them into a message, and the holder of a share link never does. |
| Pin, archive, mark as settled | ✓ | ✓ | |
| Delete a thread, and get it back within 30 days | ✓ | ✓ | Deleting asks first, and says what goes with the thread: its notes (quoting their start) and its share links, which end. The thread goes to Recently deleted on its computer, with its transcript, notes and attachments, and comes back from the Undo on the message that says it was deleted, or from Recently deleted (laptop: Settings, or the sidebar's menu; phone: the chip above the list, or the computer's page). After 30 days it is deleted for good. A computer whose daemon is 0.6.15 or older deletes for good at once, as before. On the computer itself: `agentc trash`. |
| Snooze a thread | — | — | The laptop's command palette can set a time ("Snooze Current Thread for 1 Hour"), but nothing acts on it: the thread stays where it is, on both apps. To be finished or taken out. |

### What a search puts first

A search looks at a thread's name, at everything in the thread, and at what stands on its row. What it finds
is listed under where the words were found, in this order:

1. **In the name.**
2. **In messages:** what you typed and what the assistant answered. Side questions, questions put to you and
   plans put to you to approve count as said too.
3. **In thinking and tool calls:** everything else that happened in the thread: thinking, commands and what
   they printed, files that were read, notices, and the summary that a handoff or a compaction leaves behind.
4. **In the folder, branch or computer.**

Within each group the better match comes first: the word itself before a longer word that starts with it
("port" before "portable"), and both before a word it is only part of ("report"); several words next to each
other before the same words elsewhere in one message, and those before words found in different messages.
Equally good matches come newest first, going by when the words were said and not by when the thread was last
worked in. A thread is listed once, in the best group it is found in.

Each result says where the words were found (*You*, *Tool call*, *Thinking*…), when, and shows the place.

The daemon does the looking and the ordering, so the first results it sends are the best ones and not merely
the newest. With a computer whose daemon does not order its results yet (0.6.9 and before) the apps still
show the four groups, newest first within each; only the finer order within a group is missing.

## Share links

A link shows one thread in a browser to someone who has not paired: nothing to install, no account. It
follows the thread as it goes on, it is for that thread only, and it can be ended at any time.

What is chosen when a link is made:

| | The choices |
| --- | --- |
| What they can do | **Read** (as it comes). **Read and write, each message through you**: what they write waits in the thread until you send it on or discard it, and the assistant has not seen it until then. **Read and write, straight to the assistant**: their messages reach the assistant as yours do, and they can stop its turn and answer the questions it asks. |
| What they see | **What was said** (as it comes): your messages and the assistant's answers. Thinking, commands, their output and file contents are left out by the daemon before anything is sent, and only counted ("12 steps"). **The whole thread**: all of it, as you see it. |
| How long it is good for | 1 hour, 1 day, **7 days** (as it comes), 30 days, or until it is revoked. |
| Who it is for | A name. It stands on every message they send, in the thread and in what the assistant is told. |

Whatever the link, its holder cannot allow or deny a tool call, approve a plan, run a `!` command, attach a
file, change the model or the permission mode, or see another thread, a file or a terminal. Those stay with
paired devices.

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Make a link to a thread | ✓ | ✓ | Phone: Share… in the thread's ⋮ menu, and in the menu of its row in the list (long-press). Laptop: Share… in the thread's right-click menu, the button on its info card, "Share Current Thread…" in the command palette. On the computer itself: `agentc share SESSION`. The link is put on the clipboard. |
| A thread's links: who each is for, what it allows, until when, when it was last opened, in how many browsers it is open now | ✓ | ✓ | In the same place where a link is made. |
| Copy a link again | ✓ | ✓ | The phone can also hand it to another app (Send…). |
| Revoke a link | ✓ | ✓ | Whoever has it open is disconnected at once. `agentc share revoke ID`. |
| All the links of a computer in one list | ✓ | ✓ | Phone: Host → Shared links. Laptop: Settings → Hosts & Devices. `agentc share list`. |
| See in the list of threads which ones are shared, and whether one is open in a browser now | ✓ | ✓ | A link sign by the thread's name, and "Shared · open in 1 browser". |
| A message that waits for you: read it, send it on to the assistant, or discard it | ✓ | ✓ | Above the message box. The thread says "Message waiting" in the list and a notification is raised. The guest is told what became of it. |
| What came through a link is marked as such, with the name | ✓ | ✓ | "Riya · through a shared link" on the message. A turn that the holder of a link stopped says that it was them, not you. |

Good to know:

- **Anyone who has the link can use it**, until it runs out or is revoked. It is as good as a key: send it
  the way you would send one.
- The address is the computer's public one (its tunnel). A computer without one makes links that open only
  on the computer itself (or on its own network, if its daemon listens there), and the apps say so on the
  link. Once the computer has its address again, the same link is listed with it.
- The part after `#` is the link's key. A browser does not send that part to any server, and what the page
  shows travels encrypted from the daemon to the browser, as it does for the apps.
- A link outlives a restart of the daemon. It ends when it is revoked, when its time is up, or when its thread
  is deleted (and restoring the thread from Recently deleted does not bring it back).
- Through one link, a message at a time: up to five can wait for you, each up to 16,000 characters. A link
  can be open in 24 browsers at once.
- Any thread in the list can be shared, also one that no app has opened yet (a conversation started in a
  terminal, say): the daemon takes it up when the link is made, as it does when an app opens it.
- When the computer cannot be asked for a thread's links (no connection), the apps say that they do not
  know them. They do not say that there are none.

## Reading what the agent does

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Replies as they are written, thinking, tool calls, diffs, plans, to-dos | ✓ | ✓ | |
| A command's output as text, with its exit code | ✓ | ✓ | |
| The full output of a tool call that the thread shows shortened | ✓ | ✓ | |
| Commands left running in the background: live output, Stop | ✓ | ✓ | Laptop: the Activity panel. Phone: the chips above the message box. |
| Subagents: what each is doing, and stopping one | ✓ | ✓ | |
| Prompts the agent scheduled for itself | ✓ | ✓ | They end when the agent's process ends; see "Restarts" below. |
| What finished background commands and subagents reported | ✓ | ✓ | |
| Artifacts, with comments back to the agent | ✓ | ✓ | |
| What a turn changed, and revert it | ✓ | ✓ | The phone shows what a revert would undo before doing it; the laptop does not yet. |
| Usage and cost | ✓ | ✓ | |

## Answering the agent

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Allow or deny a tool call, answer a question, review a plan | ✓ | ✓ | Laptop: a bare Enter never approves. |
| Answer from the notification, without opening the app | ✓ | — | Not possible in a Linux desktop notification in a dependable way. |

## Terminals

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Open a shared terminal, type, resize | ✓ | ✓ | The same tmux terminal can be open on both at once. |
| Open a link, also one that wraps over several rows | ✓ | ✓ | Phone: the Links list. Laptop: a click. |
| Select and copy any number of lines | ✓ | ✓ | Phone: the Select text page (⋮, or the last entry of the long-press menu). Laptop: the mouse; Ctrl+Shift+C, or ⌘C on a Mac. |
| Paste | ✓ | ✓ | Laptop: Ctrl+Shift+V (⌘V on a Mac), the right-click menu, and on Linux a middle click. |
| Paste a command or a code block from the thread at the prompt, without running it | — | ✓ | Laptop: right-click the code block or the command. Not planned for the phone, where a long-press copies. |
| Attach again by itself after the connection was lost | ✓ | ✓ | |
| Rename a terminal | ✓ | ✓ | Laptop: right-click the terminal or its tab. |

## A computer's desktop

The graphical desktop of a paired computer, to look at and to use, inside the same encrypted connection as
everything else: no port is opened on the computer and there is no password of its own. It is offered for
a computer whose daemon has it (after 0.6.9) and that has a desktop the daemon can show:

- **GNOME on Wayland** (Ubuntu's desktop): the daemon shows it itself. It needs GStreamer's PipeWire plugin
  (`gstreamer1.0-pipewire`), and `x264enc` or `vp8enc` for video; without those it sends still pictures.
- **wlroots compositors** (labwc on a Raspberry Pi, sway, wayfire): through `wayvnc`, which has to be
  installed. The daemon starts one of its own while somebody looks, on a socket only that user can reach.
- **X11 sessions** (Xfce, MATE, Cinnamon, KDE or i3 on X11, and the sessions xrdp keeps for a remote
  login): the daemon shows them itself, with the session's own X key, and nothing has to be installed. The
  pictures are tiles, or video where GStreamer with `x264enc` or `vp8enc` is installed. The screen keeps
  its size (an xrdp session has the size of the RDP client that last connected).
- **Anything else with a VNC server or screen sharing of its own** (a Mac's Screen Sharing, KDE's on
  Wayland, x11vnc): name it in the daemon's configuration (`desktopVnc`, see the README). The daemon signs
  in to it; the apps never see its password.

Not shown yet: a computer nobody is logged in to graphically.

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| See the desktop and use it with the pointer and the keys | ✓ | ✓ | Phone: Terminals → Desktop of the computer, or its Host page. Laptop: the screen button in the title bar, the command palette, the computer's menu. |
| A moving picture | ✓ | ✓ | GNOME: video (H.264, or VP8), decoded by the phone's own chip; up to 60 pictures a second on a good line. Through a VNC server: what that server sends, usually tiles. |
| Choose between a sharp picture and a light one | ✓ | ✓ | Sharp, Balanced, Data saver. |
| Click, right-click, middle-click, drag, scroll | ✓ | ✓ | Phone: a tap is a click where it lands, a long press the right button, a tap and then a drag holds the button down; two fingers scroll, or zoom the picture. Or use the screen as a touchpad. |
| A mouse and a keyboard plugged into the phone or tablet | ✓ | n/a | All buttons and the wheel; the side buttons go to the desktop instead of closing the page. From Android 16 QPR2 the keys Android keeps for itself (Alt+Tab, the Windows key) go to the desktop too while it is open. |
| Type with the keyboard on the screen, in any script | ✓ | n/a | Also what the computer's keyboard layout has no key for (₹, é, emoji), on GNOME, wlroots and X11 desktops. Through another VNC server: what that server can type. |
| The key combinations the device keeps for itself | ✓ | ✓ | From a list: Ctrl+Alt+Del, Alt+Tab, the Super key and others. The laptop also hands its own shortcuts to the desktop while it has the keys. |
| Copy on one, paste on the other | ✓ | ✓ | Text, both ways. |
| A screen that is locked | ✓ | ✓ | GNOME: the app says so and can unlock it; the daemon locks it again when the last viewer has left. |
| A screen of the viewer's own size | ✓ | ✓ | GNOME: when the computer's own monitor is off (a laptop with its lid closed), or when asked for. |
| The picture stays and comes back by itself when the connection was lost | ✓ | ✓ | |
| Switch it off for a computer | — | — | `"desktop": false` in the daemon's configuration. The holder of a share link never gets it. |

## On a tablet

The phone app on a wide screen (from 600 dp; a phone on its side stays a phone): the sections are on a rail
at the side instead of a bar at the bottom, and from 760 dp the list (threads, files, terminals) stays on
the left while what was opened from it is on the right. The line between the two can be dragged. A
computer's desktop takes the whole screen.

## Connection, restarts and updates

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| See that the connection is lost, and try again now | ✓ | ✓ | |
| The computer's tunnel comes back where QUIC is blocked | — | — | The daemon (0.6.13): a VPN or a Tailscale exit node can stop cloudflared's QUIC; after a minute without a connection agentc starts it again over HTTP/2. `agentc status` says when the tunnel has no connection. |
| Back in the app, a connection the device cut meanwhile is found and remade at once | ✓ | ✓ | Phone: on its return from another app; nothing is shown for a reconnect that takes under 4 s, and connections are kept for 5 minutes in the background. Laptop: when the window gets the focus or the network comes back. |
| A message sent without a connection is held and sent when it is back | ✓ | ✓ | |
| Notifications raised while the app was away are shown on return | ✓ | ✓ | |
| Notifications while the app is closed | ✓ | — | Phone: push. The laptop app has to be running. |
| A thread that a restart cut off says what it lost and is marked Interrupted | ✓ | ✓ | The agent is told with the next message. |
| The app updates itself | — | ✓ | Linux: the `.deb` (asks for the password once) and the AppImage. macOS: the app in Applications. Phone: install the new APK over the old one. |

## Files on the computer

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Browse, open, edit, rename and delete files | ✓ | ✓ | |
| Send a file to the computer, fetch one from it | ✓ | ✓ | |
| See where an upload has got to, and stop it | ✓ | ✓ | The file, a bar, how much at what speed, which of how many; Cancel removes the part already sent. At the end what arrived, or what failed and why. Laptop: it goes on, and is shown again, when you switch thread or tab. |
| An upload rides out a dropped connection | ✓ | ✓ | It waits up to 5 minutes for the computer to be back and goes on where it was. |
| A picture at full resolution when zoomed in | ✓ | ✓ | Phone: shown at screen size, loaded at up to 4096 px a side once you zoom in or double-tap (double tap zooms in at the finger and back). Laptop: shown from the whole file. |

## Setting things up

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Several computers in one app | ✓ | ✓ | |
| Paired devices: list them, unpair one or all others | ✓ | ✓ | |
| Providers: Codex and OpenRouter key, models, custom models, other ACP agents | ✓ | ✓ | |
| Claude Code: sign in with a set-up token, auto-resume after the usage limit | ✓ | ✓ | |
| Claude Code: plan usage (5-hour and weekly limits) | ✓ | ✓ | Laptop: in the Usage view. |
| Claude Code: more than one account on a computer, each with its own login and conversations | ✓ | ✓ | Laptop: Settings → Providers → Claude accounts. Phone: Manage → Claude Code. Add, sign in (open the page, paste the code), rename, remove (not while threads run as it; its folder stays). Start a thread with an account by picking it as the agent; its forks and terminals run as it too. Plan usage on the Host screen is the default account's. |
| Claude Code: `settings.json`, version and update | ✓ | — | To do on the laptop. |
| agy: MCP servers, skills, plugins, configuration files | ✓ | — | To do on the laptop. |
| The daemon's scheduled tasks | ✓ | ✓ | |
| Projects: add a folder, clone, start a repository; scripts | — | ✓ | The phone lists projects. |
| Remove a project from the list | — | ✓ | Its right-click menu, the × on its row, or Settings → Projects & Scripts. The folder, its files and threads stay. |
| Several colour themes and a key bindings editor | — | ✓ | The phone has light, dark and the system's colours. |
| Which notifications to get | ✓ | ✓ | |

## Right-click menus (laptop)

Everything on screen answers a right-click with what can be done with it, in the state it is in. The menus
are the system's own. Nothing is only in a menu: each entry is also a button, a shortcut or a command
somewhere else, except the two rows marked ✓ for the laptop above that had no place before (renaming a
terminal, pasting from the thread into the terminal). A text field keeps the editing menu (spelling, Cut,
Copy, Paste).

| Right-click on | What the menu offers |
| --- | --- |
| A thread (its row in the sidebar, its title in the title bar) | Open · Rename · Pin · Settle · New thread in this folder · Fork · Hand off to another agent · Share · Continue in a terminal · Compact context · Show folder in Files · Export as Markdown · Copy its title, folder path, branch name or thread ID · Archive · Delete |
| A project | New thread in it · Show only its threads · Show folder in Files · Open a terminal there · Copy folder path · Remove project… |
| A computer (its chip in the sidebar, its name in a thread's header) | New thread on it · Show only its threads · Reconnect · Health and processes · Copy address · Rename, unpair |
| The sidebar itself | New thread · Add a project · Pair a computer · Group threads by project · Keep working threads in their own section · Archived threads · Recently deleted |
| A message | What is under the pointer first: a link (open, copy its address), a code block (copy, paste into the terminal, quote), a picture (open, copy, save), the selection (copy, quote). Then the message: copy it as written or as plain text, quote it, save a reply as a file. Then: fork from here, rewind to here |
| A step of the agent's work | Copy the command or the output · Paste the command into the terminal · Quote the output · Open the file in Files · Copy its path · Expand, collapse, show the whole output |
| What a turn changed | Show what it changed · Put the folder back to before it |
| The thread, between messages | Find in this thread · Go to the latest message · Show or hide all steps · Export as Markdown |
| A file or folder | Open · Mention in my message · Copy its path, its path from the thread's folder, its name · New thread or terminal in a folder · Rename · Delete |
| The file list | New file · New folder · Upload a file · New thread or terminal here · Copy folder path · Show hidden files · Refresh |
| A line of an open file | Copy the line, or its path and line number · Quote it in my message |
| A tab of the side panel | Close · Close other tabs · Close all · Reopen closed tab · Use the whole window |
| A terminal, and its tab | Copy · Paste · Select everything on screen · Quote the selection · Copy folder path · New terminal · Rename · End |
| A command left running in the background | Show or hide its output · Copy the command or the output · Paste the command into the terminal · Stop it |
| A scheduled task | Run now · Edit · Pause or resume · Copy its prompt or schedule · Delete |
| Something attached to the message being written | Turn a quote into text · Copy · Remove |
| The line that says the connection is down | Try again now · Computers and pairing · Copy what it says |

## macOS

The daemon and the laptop app run on macOS (Apple silicon and Intel) with the same features as on Linux.
What is done differently there:

| | Linux | macOS |
| --- | --- | --- |
| What keeps the daemon running | a systemd user service | a launchd agent of the user (`dev.agentc.agentc`); `agentc install` sets up either |
| Where the daemon's log is | the journal | `~/Library/Logs/agentc/agentc.log` |
| Running while nobody is logged in | `loginctl enable-linger` | not without a login at the Mac's screen: installed over ssh alone, it runs until the Mac restarts |
| Shortcuts | on Ctrl | on ⌘, written as Mac menus write them. Control is left to text fields and the shell. "Previous thread" is ⌃Tab |
| Copy and paste in a terminal | Ctrl+Shift+C / Ctrl+Shift+V, a middle click | ⌘C / ⌘V |
| The menu bar | hidden | at the top of the screen, as for every Mac program |
| "Keep running when the window is closed" | in the system tray | in the Dock |
| ⌘W / Ctrl+W | closes a tab of the side panel, then the terminal drawer | the same, and with nothing left to close, the window (the app stays in the Dock) |
| Memory pressure in the health view | PSI figures | not measured by macOS; the view says so |
| "Open in editor" (Advanced) | the editor's command | the editor by its name |
| Deleting a file from the Files panel | to the trash | to the Trash (`~/.Trash`); a file on another disk is deleted for good, after asking a second time |
| Packages | `.deb`, AppImage | the app in a `.dmg`, and a `.zip` for its self-update. Not signed with an Apple Developer ID: macOS asks before the first start of a downloaded copy |

How the macOS side is checked: nobody who works on this has a Mac at hand, so it is built and tested on
GitHub's Mac machines (`.github/workflows/macos.yml`; see the README's Tests). That covers the daemon, the
real launchd service, the app's tests and the packaged app replacing itself. It does not cover what only a
person at a Mac sees:

- how the app looks there (the title bar beside the window buttons, the menus, the Dock icon);
- the first start of a downloaded copy, with macOS asking whether to open it;
- notifications as macOS shows them, and their click bringing the window back;
- the terminal with real keys (the tests that press them need `xdotool`, which is Linux-only);
- a Mac reached only over ssh, with nobody logged in at its screen.

## Laptop only, behind Settings → Advanced

These belong to a workbench rather than to a companion for agents, and are off unless switched on:
source control (stage, commit, push, branches, stashes, worktrees), pull requests and issues, the browser
preview, and "open in my editor".
