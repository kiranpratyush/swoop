"""A small timetable whose list view hides what matters: whether a train runs tomorrow and has seats."""
import json, sys, datetime
import gi
gi.require_version("Gtk", "4.0")
from gi.repository import Gtk, GLib

log = open(sys.argv[1], "a", buffering=1)
def emit(kind, **kw): log.write(json.dumps({"kind": kind, **kw}) + "\n")
day = datetime.date.today() + datetime.timedelta(days=1)
runs = lambda ok: ("Runs on " if ok else "Does NOT run on ") + day.strftime("%A")
trains = [("Coastal Express", "dep 13:40, arrives 20:30 next day", runs(True) + ". 41 seats left. Fare 780."),
          ("Humsafar", "dep 12:15, arrives 14:10 next day", runs(False) + ". Next run in 3 days."),
          ("Prashanti", "dep 11:30, arrives 16:45 next day", runs(True) + ". 12 seats left. Fare 1150."),
          ("Duronto", "dep 10:00, arrives 15:20 next day", runs(True) + ". FULLY BOOKED, waiting list 212.")]
Gtk.init()
Gtk.Settings.get_default().set_property("gtk-font-name", "Sans 18")
win = Gtk.Window(title="Trains Bengaluru to Bhubaneswar")
box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=24, margin_top=60, margin_start=80, margin_end=80)
box.append(Gtk.Label(label="Bengaluru to Bhubaneswar: all trains", xalign=0))
info = Gtk.Label(label="", xalign=0)
for name, times, detail in trains:
    row = Gtk.Box(spacing=30)
    row.append(Gtk.Label(label=f"{name}: {times}", xalign=0, hexpand=True))
    for text, kind in (("Details", "details"), ("Book", "book")):
        b = Gtk.Button(label=text)
        b.connect("clicked", lambda _, n=name, d=detail, k=kind: (emit(k, train=n), info.set_label(f"{n}: {d}" if k == "details" else f"{n} booked")))
        row.append(b)
    box.append(row)
box.append(info)
win.set_child(box); win.fullscreen(); win.present()
GLib.timeout_add(300, lambda: emit("ready", w=win.get_width(), h=win.get_height()) or False)
GLib.MainLoop().run()
