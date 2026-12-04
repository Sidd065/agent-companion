#!/usr/bin/env python3
"""A window for the tests of the GNOME desktop: something to look at, and a record of what is done to it.

It fills the screen with four quarters in plain colours (red, green, blue, yellow from the top left) and has a
text field at the bottom that has the keyboard. Every pointer event, the text of the field as it changes, and
what F8 and F9 do with the clipboard are written to the file named on the command line, one JSON object per
line:

  F8  copies a fixed text to the clipboard
  F9  writes down what the clipboard holds
"""
import json
import sys

import gi

gi.require_version('Gdk', '4.0')
gi.require_version('Gtk', '4.0')
from gi.repository import Gdk, Gio, GLib, Gtk  # noqa: E402

out = open(sys.argv[1], 'a', buffering=1)
COPIED = 'copied in the GNOME session — ñ ✓'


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


def on_activate(app):
    provider = Gtk.CssProvider()
    provider.load_from_data(CSS)
    Gtk.StyleContext.add_provider_for_display(Gdk.Display.get_default(), provider, Gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)

    win = Gtk.ApplicationWindow(application=app, decorated=False)
    grid = Gtk.Grid(row_homogeneous=True, column_homogeneous=True, hexpand=True, vexpand=True)
    for i in range(4):
        box = Gtk.Box(hexpand=True, vexpand=True)
        box.add_css_class(f'q{i}')
        grid.attach(box, i % 2, i // 2, 1, 1)
    overlay = Gtk.Overlay()
    overlay.set_child(grid)
    entry = Gtk.Entry(halign=Gtk.Align.CENTER, valign=Gtk.Align.END)
    overlay.add_overlay(entry)
    win.set_child(overlay)

    entry.connect('changed', lambda e: log(ev='text', text=e.get_text()))
    entry.connect('activate', lambda e: log(ev='enter', text=e.get_text()))

    motion = Gtk.EventControllerMotion()
    motion.connect('motion', lambda c, x, y: log(ev='motion', x=round(x), y=round(y)))
    motion.connect('enter', lambda c, x, y: log(ev='enter-pointer', x=round(x), y=round(y)))
    grid.add_controller(motion)
    click = Gtk.GestureClick()
    click.set_button(0)
    click.connect('pressed', lambda g, n, x, y: log(ev='button', down=True, button=g.get_current_button(), x=round(x), y=round(y)))
    click.connect('released', lambda g, n, x, y: log(ev='button', down=False, button=g.get_current_button(), x=round(x), y=round(y)))
    grid.add_controller(click)
    scroll = Gtk.EventControllerScroll.new(Gtk.EventControllerScrollFlags.BOTH_AXES)
    scroll.connect('scroll', lambda c, dx, dy: (log(ev='scroll', dx=round(dx, 2), dy=round(dy, 2)), True)[1])
    grid.add_controller(scroll)

    def read_done(clipboard, result):
        try:
            log(ev='clipboard', text=clipboard.read_text_finish(result))
        except GLib.Error as e:
            log(ev='clipboard', error=e.message)

    def on_key(controller, keyval, keycode, state):
        clipboard = Gdk.Display.get_default().get_clipboard()
        if keyval == Gdk.KEY_F8:
            clipboard.set(COPIED)
            log(ev='copied')
            return True
        if keyval == Gdk.KEY_F9:
            clipboard.read_text_async(None, read_done)
            return True
        return False

    keys = Gtk.EventControllerKey()
    keys.set_propagation_phase(Gtk.PropagationPhase.CAPTURE)
    keys.connect('key-pressed', on_key)
    win.add_controller(keys)

    win.fullscreen()
    win.present()
    entry.grab_focus()
    GLib.timeout_add(300, lambda: (log(ev='ready', w=win.get_width(), h=win.get_height()), False)[1])


app = Gtk.Application(application_id='dev.agentc.testscreen', flags=Gio.ApplicationFlags.NON_UNIQUE)
app.connect('activate', on_activate)
app.run([])
