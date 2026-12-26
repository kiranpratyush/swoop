"""A button that says Wait, and now and then POP for a while: a job that only patience can do."""
import json, os, sys
import gi
gi.require_version("Gtk", "4.0")
from gi.repository import Gtk, GLib

GOAL = 8 if os.environ.get("SWOOP_LIVE") else 3
log = open(sys.argv[1], "a", buffering=1)
def emit(kind, **kw): log.write(json.dumps({"kind": kind, **kw}) + "\n")
Gtk.init()
win = Gtk.Window(title="Pop")
fixed = Gtk.Fixed()
button = Gtk.Button(label="Wait"); button.set_size_request(400, 200)
text = Gtk.Label(label="Pops so far: 0 of " + str(GOAL))
fixed.put(button, 700, 400); fixed.put(text, 700, 700)
win.set_child(fixed)
state = {"ready": False, "pops": 0}
def ready():
    state["ready"] = True; button.set_label("POP NOW"); emit("shown"); return False
def clicked(_):
    if not state["ready"]:
        emit("early"); return
    state["ready"] = False; state["pops"] += 1; emit("pop")
    text.set_label(f"Pops so far: {state['pops']} of {GOAL}")
    if state["pops"] == GOAL: button.set_label("Game over, you won")
    else: button.set_label("Wait"); GLib.timeout_add(2500, ready)
button.connect("clicked", clicked)
win.fullscreen(); win.present()
GLib.timeout_add(300, lambda: emit("ready", w=win.get_width(), h=win.get_height()) or False)
GLib.timeout_add(5000, ready)
GLib.MainLoop().run()
