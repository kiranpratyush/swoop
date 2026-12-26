"""Item numbers that come in one at a time, each to be typed into a field and saved."""
import json, sys
import gi
gi.require_version("Gtk", "4.0")
from gi.repository import Gtk, GLib

log = open(sys.argv[1], "a", buffering=1)
def emit(kind, **kw): log.write(json.dumps({"kind": kind, **kw}) + "\n")
CODES = ["4821", "MK70", "1935", "TR88", "6062"]
Gtk.init()
win = Gtk.Window(title="Incoming items")
fixed = Gtk.Fixed()
code, status = Gtk.Label(), Gtk.Label(label="Saved: none")
entry = Gtk.Entry(); entry.set_size_request(400, 60)
save = Gtk.Button(label="Save"); save.set_size_request(200, 60)
for w, y in ((code, 250), (entry, 400), (save, 520), (status, 650)): fixed.put(w, 600, y)
win.set_child(fixed)
at = {"i": -1, "saved": []}
def show(text): code.set_markup(f'<span size="30000">{text}</span>')
def nxt():
    at["i"] += 1
    if at["i"] < len(CODES): show("New item: " + CODES[at["i"]]); emit("came", text=CODES[at["i"]])
    else: show("Closed for today. No more items.")
    return False
def saved(_):
    emit("save", text=entry.get_text()); at["saved"].append(entry.get_text())
    status.set_label("Saved: " + ", ".join(at["saved"])); entry.set_text("")
    if 0 <= at["i"] < len(CODES) and entry.get_text() == "" and at["saved"][-1].upper() == CODES[at["i"]]:
        show("Waiting for the next item"); GLib.timeout_add(4000, nxt)
save.connect("clicked", saved)
show("Waiting for the next item")
win.fullscreen(); win.present()
GLib.timeout_add(300, lambda: emit("ready", w=win.get_width(), h=win.get_height()) or False)
GLib.timeout_add(6000, nxt)
GLib.MainLoop().run()
