#!/usr/bin/env python3
"""A window for the tests of a wlroots desktop and of an X11 one: something to look at, and a record of what is
done to it.

The same as gnome_screen.py, for GTK 3 (what a Raspberry Pi has): four quarters in plain colours (red, green,
blue, yellow from the top left) and a text field at the bottom that has the keyboard. Every pointer event, the
text of the field as it changes, and what F8 and F9 do with the clipboard are written to the file named on the
command line, one JSON object per line:

  F8  copies a fixed text to the clipboard
  F9  writes down what the clipboard holds

No GApplication: the window needs no session bus, so the test's compositor can run without one. Where there is
no window manager to make it fill the screen (an X server of a test's own), SCREEN_SIZE=1280x720 gives it that
size, at the top left.
"""
import os
import json
import sys

import gi

gi.require_version('Gdk', '3.0')
gi.require_version('Gtk', '3.0')
from gi.repository import Gdk, GLib, Gtk  # noqa: E402

out = open(sys.argv[1], 'a', buffering=1)
COPIED = 'copied in the test session — ñ ✓'


def log(**kw):
    out.write(json.dumps(kw, ensure_ascii=False) + '\n')


CSS = b"""
.q0 { background: rgb(200, 30, 30); }
.q1 { background: rgb(30, 170, 30); }
.q2 { background: rgb(30, 60, 220); }
.q3 { background: rgb(230, 220, 40); }
window { background: black; }
entry { min-width: 360px; margin: 8px; }
"""

provider = Gtk.CssProvider()
provider.load_from_data(CSS)
Gtk.StyleContext.add_provider_for_screen(Gdk.Screen.get_default(), provider, Gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)

win = Gtk.Window(decorated=False)
grid = Gtk.Grid(row_homogeneous=True, column_homogeneous=True, hexpand=True, vexpand=True)
for i in range(4):
    box = Gtk.EventBox(hexpand=True, vexpand=True)
    box.get_style_context().add_class(f'q{i}')
    grid.attach(box, i % 2, i // 2, 1, 1)
area = Gtk.EventBox()
area.add(grid)
area.add_events(Gdk.EventMask.POINTER_MOTION_MASK | Gdk.EventMask.BUTTON_PRESS_MASK | Gdk.EventMask.BUTTON_RELEASE_MASK
                | Gdk.EventMask.SCROLL_MASK | Gdk.EventMask.SMOOTH_SCROLL_MASK | Gdk.EventMask.ENTER_NOTIFY_MASK)
overlay = Gtk.Overlay()
overlay.add(area)
entry = Gtk.Entry(halign=Gtk.Align.CENTER, valign=Gtk.Align.END)
overlay.add_overlay(entry)
win.add(overlay)



def at(e):
    """Where in the window an event is: its own coordinates are those of the piece of window it fell on."""
    _, x, y = e.window.get_origin()
    _, wx, wy = win.get_window().get_origin()
    return {'x': round(e.x + x - wx), 'y': round(e.y + y - wy)}


entry.connect('changed', lambda e: log(ev='text', text=e.get_text()))
entry.connect('activate', lambda e: log(ev='enter', text=e.get_text()))
area.connect('motion-notify-event', lambda w, e: log(ev='motion', **at(e)))
area.connect('enter-notify-event', lambda w, e: log(ev='enter-pointer', **at(e)))
area.connect('button-press-event', lambda w, e: e.type == Gdk.EventType.BUTTON_PRESS and log(ev='button', down=True, button=e.button, **at(e)))
area.connect('button-release-event', lambda w, e: log(ev='button', down=False, button=e.button, **at(e)))


def on_scroll(widget, e):
    ok, dx, dy = e.get_scroll_deltas()
    if not ok:
        dx = {Gdk.ScrollDirection.LEFT: -1, Gdk.ScrollDirection.RIGHT: 1}.get(e.direction, 0)
        dy = {Gdk.ScrollDirection.UP: -1, Gdk.ScrollDirection.DOWN: 1}.get(e.direction, 0)
    log(ev='scroll', dx=round(dx, 2), dy=round(dy, 2))
    return True


area.connect('scroll-event', on_scroll)
clipboard = Gtk.Clipboard.get(Gdk.SELECTION_CLIPBOARD)


def on_key(widget, e):
    if e.keyval == Gdk.KEY_F8:
        clipboard.set_text(COPIED, -1)
        clipboard.store()
        log(ev='copied')
        return True
    if e.keyval == Gdk.KEY_F9:
        clipboard.request_text(lambda c, text: log(ev='clipboard', text=text))
        return True
    return False


win.connect('key-press-event', on_key)
win.connect('destroy', Gtk.main_quit)
size = os.environ.get('SCREEN_SIZE')
if size:
    sw, sh = (int(v) for v in size.split('x'))
    win.set_default_size(sw, sh)
    win.move(0, 0)
win.fullscreen()
win.show_all()
entry.grab_focus()
GLib.timeout_add(300, lambda: (log(ev='ready', w=win.get_allocated_width(), h=win.get_allocated_height()), False)[1])
Gtk.main()
