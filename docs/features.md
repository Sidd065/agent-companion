# What each app can do

One list for both apps. The phone app and the laptop app talk to the same daemon and are meant to offer the
same things. They were built at different times and had drifted apart: a feature added to one was not added to
the other, and nobody noticed until it was missed.

**Rule:** a change that adds or removes something a user can do updates this list in the same commit. A row
with one side empty is either work to be done or a decision, and the note says which.

✓ is there · — is not there · the note says what is different or why.

## A thread

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Start a thread: agent, folder, model, permission mode | ✓ | ✓ | |
| Send a message while the agent works (queue it, or steer the turn) | ✓ | ✓ | |
| Stop the turn | ✓ | ✓ | |
| Keep what you typed, per thread, until you send it | ✓ | ✓ | Kept on the device, not on the daemon. |
| Attach files and pictures | ✓ | ✓ | Laptop also by paste and by dropping on the window. |
| See the pictures you attached in your message | ✓ | ✓ | |
| Rename a thread | ✓ | ✓ | |
| Export a thread as Markdown | ✓ | ✓ | |
| Fork from a message, rewind to a message | ✓ | ✓ | |
| Hand the work off to another agent | ✓ | ✓ | |
| Compact the conversation | ✓ | ✓ | |
| Ask a side question (`/btw`) | ✓ | ✓ | |
| Search threads and what was said in them | ✓ | ✓ | |
| Notes on a thread | ✓ | ✓ | Kept on the device. |
| Pin, archive, mark as settled | ✓ | ✓ | |
| Snooze a thread | — | ✓ | Not planned for the phone. |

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
| Select and copy any number of lines | ✓ | ✓ | Phone: the Select text page (⋮, or the last entry of the long-press menu). Laptop: the mouse, Ctrl+Shift+C. |
| Paste | ✓ | ✓ | |
| Attach again by itself after the connection was lost | ✓ | ✓ | |
| Rename a terminal | ✓ | — | To do on the laptop. |

## Connection, restarts and updates

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| See that the connection is lost, and try again now | ✓ | ✓ | |
| A message sent without a connection is held and sent when it is back | ✓ | ✓ | |
| Notifications raised while the app was away are shown on return | ✓ | ✓ | |
| Notifications while the app is closed | ✓ | — | Phone: push. The laptop app has to be running. |
| A thread that a restart cut off says what it lost and is marked Interrupted | ✓ | ✓ | The agent is told with the next message. |
| The app updates itself | — | ✓ | Phone: install the new APK over the old one. |

## Files on the computer

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Browse, open, edit, rename and delete files | ✓ | ✓ | |
| Send a file to the computer, fetch one from it | ✓ | ✓ | |

## Setting things up

| What you can do | Phone | Laptop | Notes |
| --- | :-: | :-: | --- |
| Several computers in one app | ✓ | ✓ | |
| Paired devices: list them, unpair one or all others | ✓ | ✓ | |
| Providers: Codex and OpenRouter key, models, custom models, other ACP agents | ✓ | ✓ | |
| Claude Code: sign in with a set-up token, auto-resume after the usage limit | ✓ | ✓ | |
| Claude Code: plan usage (5-hour and weekly limits) | ✓ | ✓ | Laptop: in the Usage view. |
| Claude Code: `settings.json`, version and update | ✓ | — | To do on the laptop. |
| agy: MCP servers, skills, plugins, configuration files | ✓ | — | To do on the laptop. |
| The daemon's scheduled tasks | ✓ | ✓ | |
| Projects: add a folder, clone, start a repository; scripts | — | ✓ | The phone lists projects. |
| Several colour themes and a key bindings editor | — | ✓ | The phone has light, dark and the system's colours. |
| Which notifications to get | ✓ | ✓ | |

## Laptop only, behind Settings → Advanced

These belong to a workbench rather than to a companion for agents, and are off unless switched on:
source control (stage, commit, push, branches, stashes, worktrees), pull requests and issues, the browser
preview, and "open in my editor".
