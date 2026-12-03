#!/usr/bin/env python3
"""Drive a real phone over adb: read the screen, tap by label, type, take pictures.

For the check on a real phone before a release (docs/phone-check.md), and for looking into a report from one.
With several phones attached, set ANDROID_SERIAL.

  ui.py ls [filter]            what is on the screen (every node with a label, or that takes text)
  ui.py tap <label> [n]        tap the n-th node whose text or description is <label> (exact, then contains)
  ui.py long <label> [ms]      press and hold
  ui.py tapxy X Y | longxy X Y [ms] | swipe X1 Y1 X2 Y2 [ms]
  ui.py type <text>            type into the focused field
  ui.py key <KEYCODE...>       e.g. key BACK, key ENTER
  ui.py wait <label> [secs]    until a node with that label is on the screen
  ui.py gone <label> [secs]    until no node has that label
  ui.py shot <name>            picture -> $AGENTC_PHONE_ROOT/shots/<name>.png (+ a half-size <name>.s.png)
  ui.py has <label>            exit 0 when it is on the screen
"""
import os
import re
import subprocess
import sys
import time
import xml.etree.ElementTree as ET

import shutil

ADB = os.environ.get('ADB') or shutil.which('adb') or os.path.join(
    os.environ.get('ANDROID_HOME', os.path.expanduser('~/android-sdk')), 'platform-tools', 'adb')
SHOTS = os.path.join(os.environ.get('AGENTC_PHONE_ROOT', '/tmp/agentc-phone-check'), 'shots')


def adb(*a, text=False, timeout=40):
    # adb picks the phone named by ANDROID_SERIAL by itself.
    return subprocess.run([ADB, *a], capture_output=True, text=text, timeout=timeout)


def dump():
    last = ''
    for _ in range(4):
        r = adb('exec-out', 'uiautomator', 'dump', '/dev/tty')
        out = r.stdout.decode('utf-8', 'replace')
        i, j = out.find('<?xml'), out.rfind('</hierarchy>')
        if i >= 0 and j > i:
            return ET.fromstring(out[i:j + 12])
        # Some builds refuse /dev/tty: write a file and read it back.
        adb('shell', 'uiautomator', 'dump', '/sdcard/window_dump.xml')
        r = adb('exec-out', 'cat', '/sdcard/window_dump.xml')
        out2 = r.stdout.decode('utf-8', 'replace')
        i, j = out2.find('<?xml'), out2.rfind('</hierarchy>')
        if i >= 0 and j > i:
            return ET.fromstring(out2[i:j + 12])
        last = (out + ' | ' + out2)[:300]
        time.sleep(0.6)
    raise SystemExit('could not read the screen: ' + last)


def bounds(n):
    m = re.match(r'\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]', n.get('bounds', ''))
    return tuple(int(x) for x in m.groups()) if m else (0, 0, 0, 0)


def nodes(root):
    out = []
    for n in root.iter('node'):
        t, d = n.get('text', ''), n.get('content-desc', '')
        cls = n.get('class', '').split('.')[-1]
        if t or d or cls == 'EditText':
            out.append(n)
    return out


def label(n):
    return n.get('text', '') or n.get('content-desc', '')


def find(root, want):
    ns = nodes(root)
    exact = [n for n in ns if n.get('text', '') == want or n.get('content-desc', '') == want]
    if exact:
        return exact
    low = want.lower()
    return [n for n in ns if low in n.get('text', '').lower() or low in n.get('content-desc', '').lower()]


def centre(n):
    x1, y1, x2, y2 = bounds(n)
    return (x1 + x2) // 2, (y1 + y2) // 2


def show(root, flt=None):
    for n in nodes(root):
        t, d = n.get('text', ''), n.get('content-desc', '')
        if flt and flt.lower() not in (t + ' ' + d).lower():
            continue
        cls = n.get('class', '').split('.')[-1]
        flags = ''.join(c for c, k in (('C', 'clickable'), ('L', 'long-clickable'), ('F', 'focused'), ('S', 'selected'), ('K', 'checked'))
                        if n.get(k) == 'true')
        if n.get('enabled') == 'false':
            flags += 'x'
        x1, y1, x2, y2 = bounds(n)
        s = t.replace('\n', '\\n')
        if len(s) > 150:
            s = s[:150] + '…(%d)' % len(t)
        line = '%-9s %-4s [%4d,%4d %4d,%4d] %s' % (cls[:9], flags, x1, y1, x2, y2, s)
        if d:
            line += '  {%s}' % d.replace('\n', '\\n')[:80]
        print(line)


def main():
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    cmd, a = sys.argv[1], sys.argv[2:]
    if cmd == 'ls':
        show(dump(), a[0] if a else None)
    elif cmd in ('tap', 'long'):
        root = dump()
        found = find(root, a[0])
        if not found:
            print('NOT FOUND: %r. On screen:' % a[0])
            show(root)
            return 1
        idx = int(a[1]) - 1 if cmd == 'tap' and len(a) > 1 else 0
        n = found[min(idx, len(found) - 1)]
        x, y = centre(n)
        if cmd == 'tap':
            adb('shell', 'input', 'tap', str(x), str(y))
        else:
            ms = a[1] if len(a) > 1 else '900'
            adb('shell', 'input', 'swipe', str(x), str(y), str(x), str(y), ms)
        print('%s %r at %d,%d (%d match%s)' % (cmd, label(n)[:60], x, y, len(found), '' if len(found) == 1 else 'es'))
    elif cmd == 'tapxy':
        adb('shell', 'input', 'tap', a[0], a[1])
    elif cmd == 'longxy':
        adb('shell', 'input', 'swipe', a[0], a[1], a[0], a[1], a[2] if len(a) > 2 else '900')
    elif cmd == 'swipe':
        adb('shell', 'input', 'swipe', a[0], a[1], a[2], a[3], a[4] if len(a) > 4 else '300')
    elif cmd == 'type':
        # `input text` goes through the phone's shell: quote for it, and %s is its space.
        t = a[0].replace('%', '%%').replace(' ', '%s')
        t = "'" + t.replace("'", "'\\''") + "'"
        adb('shell', 'input', 'text', t)
    elif cmd == 'key':
        for k in a:
            adb('shell', 'input', 'keyevent', k if k.startswith('KEYCODE_') or k.isdigit() else 'KEYCODE_' + k)
    elif cmd in ('wait', 'gone'):
        secs = float(a[1]) if len(a) > 1 else 15
        end = time.time() + secs
        while True:
            root = dump()
            there = bool(find(root, a[0]))
            if there == (cmd == 'wait'):
                print('ok: %r %s' % (a[0], 'is there' if there else 'is gone'))
                return 0
            if time.time() > end:
                print('TIMEOUT waiting for %r to %s. On screen:' % (a[0], 'appear' if cmd == 'wait' else 'go'))
                show(root)
                return 1
            time.sleep(0.5)
    elif cmd == 'has':
        return 0 if find(dump(), a[0]) else 1
    elif cmd == 'shot':
        os.makedirs(SHOTS, exist_ok=True)
        p = os.path.join(SHOTS, a[0] + '.png')
        r = adb('exec-out', 'screencap', '-p')
        with open(p, 'wb') as f:
            f.write(r.stdout)
        try:
            from PIL import Image
            im = Image.open(p)
            im.resize((im.width // 2, im.height // 2), Image.LANCZOS).save(os.path.join(SHOTS, a[0] + '.s.png'))
            print(p, im.size)
        except ImportError:  # the half-size copy is a convenience
            print(p)
    else:
        print(__doc__)
        return 2
    return 0


if __name__ == '__main__':
    sys.exit(main())
