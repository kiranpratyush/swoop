"""A white page to draw on, like any paint program: it sees the pointer once per frame."""
import json
import sys

import gi

gi.require_version("Gtk", "4.0")
from gi.repository import Gdk, GLib, Gtk  # noqa: E402

log = open(sys.argv[1], "a", buffering=1)
lines = []


def emit(kind, **k):
    log.write(json.dumps({"kind": kind, **k}) + "\n")


def draw(_area, c, w, h):
    c.set_source_rgb(1, 1, 1)
    c.paint()
    c.set_source_rgb(0.1, 0.1, 0.2)
    c.set_line_width(3)
    c.set_line_cap(1)
    c.set_line_join(1)
    for line in lines:
        c.move_to(*line[0])
        for p in line:
            c.line_to(*p)
        c.stroke()


def activate(app):
    win = Gtk.ApplicationWindow(application=app, title="canvas", decorated=False)
    area = Gtk.DrawingArea(hexpand=True, vexpand=True)
    area.set_draw_func(draw)
    pen = Gtk.GestureDrag(button=1)

    def begin(_g, x, y):
        lines.append([(x, y)])

    def update(g, dx, dy):
        _, x, y = g.get_start_point()
        lines[-1].append((x + dx, y + dy))
        area.queue_draw()

    def end(g, dx, dy):
        update(g, dx, dy)
        emit("line", points=lines[-1])

    pen.connect("drag-begin", begin)
    pen.connect("drag-update", update)
    pen.connect("drag-end", end)
    area.add_controller(pen)
    win.set_child(area)
    win.fullscreen()
    win.present()
    GLib.timeout_add(400, lambda: emit("ready", w=win.get_width(), h=win.get_height()) or False)


app = Gtk.Application(application_id="swoop.canvas")
app.connect("activate", activate)
app.run([])
