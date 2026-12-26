"""Fullscreen GTK window with fixed geometry that logs every input it receives as JSONL."""
import json, sys
import gi
gi.require_version("Gtk", "4.0")
from gi.repository import Gtk, GLib

log = open(sys.argv[1], "a", buffering=1)
def emit(kind, **kw): log.write(json.dumps({"kind": kind, **kw}) + "\n")

Gtk.init()
win = Gtk.Window(title="target")
fixed = Gtk.Fixed()
entry = Gtk.Entry(); entry.set_size_request(400, 60)
button = Gtk.Button(label="Submit"); button.set_size_request(200, 60)
fixed.put(entry, 300, 300); fixed.put(button, 300, 500)
button.connect("clicked", lambda b: (emit("submit", text=entry.get_text()), b.set_label("Done")))
win.set_child(fixed)
click = Gtk.GestureClick(button=0, propagation_phase=Gtk.PropagationPhase.CAPTURE)
click.connect("pressed", lambda g, n, x, y: emit("press", n=n, x=x, y=y, button=g.get_current_button()))
click.connect("released", lambda g, n, x, y: emit("release", n=n, x=x, y=y))
win.add_controller(click)
scroll = Gtk.EventControllerScroll(flags=Gtk.EventControllerScrollFlags.VERTICAL, propagation_phase=Gtk.PropagationPhase.CAPTURE)
scroll.connect("scroll", lambda c, dx, dy: emit("scroll", dy=dy) or False)
win.add_controller(scroll)
win.fullscreen(); win.present()
GLib.timeout_add(300, lambda: emit("ready", w=win.get_width(), h=win.get_height()) or False)
GLib.MainLoop().run()
