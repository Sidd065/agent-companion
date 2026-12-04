#!/usr/bin/env python3
"""A keyboard and a mouse for a phone or tablet that has none plugged in.

Android's own `uinput` tool makes input devices in the kernel, so the system treats what they do exactly as it
treats a USB keyboard and mouse: its own shortcuts apply (Alt+Tab, the Windows key), a pointer appears, a
right-click is whatever a right-click is on that version of Android. `adb shell input` does none of that: it
hands events to the app directly.

For checking how the app behaves with a real keyboard and mouse (docs/phone-check.md). With several devices
attached, set ANDROID_SERIAL.

  hid.py <step> [<step> ...]

Steps, done in order with a short pause between them:
  key:<combo>        press and release, e.g. key:a  key:alt+tab  key:ctrl+alt+delete  key:meta  key:shift+1
  down:<key> / up:<key>   hold a key across other steps
  move:<dx>,<dy>     move the mouse (in small pieces, so that Android's acceleration stays out of it)
  click:<button>     left | right | middle | back | forward
  press:<button> / release:<button>
  wheel:<n>          clicks of the wheel, positive away from the hand
  wait:<ms>
"""
import json
import os
import shutil
import subprocess
import sys

ADB = os.environ.get('ADB') or shutil.which('adb') or os.path.join(
    os.environ.get('ANDROID_HOME', os.path.expanduser('~/android-sdk')), 'platform-tools', 'adb')

EV_SYN, EV_KEY, EV_REL = 0, 1, 2
REL_X, REL_Y, REL_HWHEEL, REL_WHEEL = 0, 1, 6, 8
UI_SET_EVBIT, UI_SET_KEYBIT, UI_SET_RELBIT = 100, 101, 102

KEYS = {
    'esc': 1, '1': 2, '2': 3, '3': 4, '4': 5, '5': 6, '6': 7, '7': 8, '8': 9, '9': 10, '0': 11, 'minus': 12, 'equal': 13,
    'backspace': 14, 'tab': 15, 'q': 16, 'w': 17, 'e': 18, 'r': 19, 't': 20, 'y': 21, 'u': 22, 'i': 23, 'o': 24, 'p': 25,
    'enter': 28, 'ctrl': 29, 'a': 30, 's': 31, 'd': 32, 'f': 33, 'g': 34, 'h': 35, 'j': 36, 'k': 37, 'l': 38,
    'shift': 42, 'z': 44, 'x': 45, 'c': 46, 'v': 47, 'b': 48, 'n': 49, 'm': 50, 'comma': 51, 'dot': 52, 'slash': 53,
    'alt': 56, 'space': 57, 'capslock': 58, 'f1': 59, 'f2': 60, 'f3': 61, 'f4': 62, 'f5': 63, 'f6': 64, 'f7': 65, 'f8': 66,
    'f9': 67, 'f10': 68, 'f11': 87, 'f12': 88, 'rctrl': 97, 'ralt': 100, 'home': 102, 'up': 103, 'pageup': 104, 'left': 105,
    'right': 106, 'end': 107, 'down': 108, 'pagedown': 109, 'insert': 110, 'delete': 111, 'meta': 125, 'rmeta': 126, 'menu': 127,
}
BUTTONS = {'left': 0x110, 'right': 0x111, 'middle': 0x112, 'back': 0x113, 'forward': 0x114}


def main():
    steps = sys.argv[1:]
    if not steps:
        print(__doc__)
        return 2
    cmds = []
    kb, mouse = 1, 2
    cmds.append({'id': kb, 'command': 'register', 'name': 'agentc test keyboard', 'vid': 0x1d6b, 'pid': 0x0101, 'bus': 'usb',
                 'configuration': [{'type': UI_SET_EVBIT, 'data': [EV_KEY]}, {'type': UI_SET_KEYBIT, 'data': sorted(set(KEYS.values()))}]})
    cmds.append({'id': mouse, 'command': 'register', 'name': 'agentc test mouse', 'vid': 0x1d6b, 'pid': 0x0102, 'bus': 'usb',
                 'configuration': [{'type': UI_SET_EVBIT, 'data': [EV_KEY, EV_REL]}, {'type': UI_SET_KEYBIT, 'data': sorted(BUTTONS.values())},
                                   {'type': UI_SET_RELBIT, 'data': [REL_X, REL_Y, REL_WHEEL, REL_HWHEEL]}]})
    # The tool runs each device's commands on a thread of that device's own: a pause is given to both, or the
    # mouse would be done before the keyboard has begun.
    def pause(ms):
        cmds.append({'id': kb, 'command': 'delay', 'duration': ms})
        cmds.append({'id': mouse, 'command': 'delay', 'duration': ms})

    # Android needs a moment to notice new devices (and shows a pointer for the mouse); what is done before
    # that is lost. A tablet took over three seconds.
    pause(int(os.environ.get('HID_SETTLE_MS', '5000')))

    def inject(dev, events, ms=120):
        cmds.append({'id': dev, 'command': 'inject', 'events': events + [EV_SYN, 0, 0]})
        pause(ms)

    for step in steps:
        kind, _, arg = step.partition(':')
        if kind == 'key':
            names = arg.lower().split('+')
            for n in names:
                inject(kb, [EV_KEY, KEYS[n], 1], 60)
            for n in reversed(names):
                inject(kb, [EV_KEY, KEYS[n], 0], 60)
        elif kind in ('down', 'up'):
            inject(kb, [EV_KEY, KEYS[arg.lower()], 1 if kind == 'down' else 0])
        elif kind == 'move':
            dx, dy = (int(v) for v in arg.split(','))
            n = max(1, max(abs(dx), abs(dy)) // 6)
            for i in range(n):
                x = dx * (i + 1) // n - dx * i // n
                y = dy * (i + 1) // n - dy * i // n
                inject(mouse, [EV_REL, REL_X, x, EV_REL, REL_Y, y], 12)
        elif kind == 'click':
            inject(mouse, [EV_KEY, BUTTONS[arg], 1], 90)
            inject(mouse, [EV_KEY, BUTTONS[arg], 0])
        elif kind in ('press', 'release'):
            inject(mouse, [EV_KEY, BUTTONS[arg], 1 if kind == 'press' else 0])
        elif kind == 'wheel':
            n = int(arg)
            for _ in range(abs(n)):
                inject(mouse, [EV_REL, REL_WHEEL, 1 if n > 0 else -1], 80)
        elif kind == 'wait':
            pause(int(arg))
        else:
            print('unknown step: ' + step)
            return 2
        pause(250)
    pause(600)
    text = '\n'.join(json.dumps(c) for c in cmds) + '\n'
    r = subprocess.run([ADB, 'shell', 'uinput', '-'], input=text.encode(), capture_output=True, timeout=180)
    out = (r.stdout + r.stderr).decode('utf-8', 'replace').strip()
    if out:
        print(out[:2000])
    return r.returncode


if __name__ == '__main__':
    sys.exit(main())
