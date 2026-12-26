//go:build linux

// Package wl is a minimal pure-Go Wayland client: just enough wire protocol to
// capture outputs and inject input over one persistent connection. Keeping the
// connection open is what makes a capture cost one frame instead of a process spawn.
package wl

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// Event is one decoded server message; read its arguments in protocol order.
type Event struct {
	Op   uint16
	data []byte
}

func (e *Event) Uint() uint32 {
	if len(e.data) < 4 {
		return 0
	}
	v := binary.NativeEndian.Uint32(e.data)
	e.data = e.data[4:]
	return v
}

func (e *Event) Int() int32 { return int32(e.Uint()) }

func (e *Event) String() string {
	n := int(e.Uint())
	pad := (n + 3) &^ 3
	if n == 0 || pad > len(e.data) {
		return ""
	}
	s := string(e.data[:n-1])
	e.data = e.data[pad:]
	return s
}

type handler func(*Event)

type Global struct {
	Name    uint32
	Version uint32
}

type Output struct {
	ID         uint32
	Name       string
	W, H       int // current mode, physical pixels
	logW, logH int // in interface pixels, once known
	Transform  int32
}

type Conn struct {
	sock *net.UnixConn

	mu       sync.Mutex // guards writes and object bookkeeping
	handlers map[uint32]handler
	nextID   uint32
	freeIDs  []uint32
	fds      []int // that came with events, in order

	Globals  map[string]Global
	Outputs  []*Output
	Seat     uint32
	Shm      uint32
	registry uint32

	done chan struct{}
	err  error
}

func Connect() (*Conn, error) {
	path := os.Getenv("WAYLAND_DISPLAY")
	if path == "" {
		return nil, errors.New("WAYLAND_DISPLAY is not set: swoop needs a Wayland session")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), path)
	}
	s, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	c := &Conn{sock: s, handlers: map[uint32]handler{}, nextID: 2, Globals: map[string]Global{}, done: make(chan struct{})}
	c.handlers[1] = c.onDisplay
	var outputs []Global
	c.registry = c.NewID(func(e *Event) {
		if e.Op != 0 {
			return
		}
		name, iface, ver := e.Uint(), e.String(), e.Uint()
		if iface == "wl_output" {
			outputs = append(outputs, Global{name, ver})
			return
		}
		c.Globals[iface] = Global{name, ver}
	})
	go c.readLoop()
	if err := c.Send(1, 1, nil, c.registry); err != nil {
		return nil, err
	}
	if err := c.Sync(); err != nil {
		return nil, err
	}
	for _, g := range outputs {
		o := &Output{}
		o.ID = c.bind(g, "wl_output", 4, o.onEvent)
		c.Outputs = append(c.Outputs, o)
	}
	if c.Seat, err = c.Bind("wl_seat", 1, nil); err != nil {
		return nil, err
	}
	if c.Shm, err = c.Bind("wl_shm", 1, nil); err != nil {
		return nil, err
	}
	if xdg, err := c.Bind("zxdg_output_manager_v1", 2, nil); err == nil {
		for _, o := range c.Outputs {
			id := c.NewID(func(e *Event) {
				if e.Op == 1 {
					o.logW, o.logH = int(e.Int()), int(e.Int())
				}
			})
			c.Send(xdg, 1, nil, id, o.ID)
		}
	}
	return c, c.Sync()
}

// LogicalSize is the output's size in interface pixels, which is what scaling changes.
func (o *Output) LogicalSize() (int, int) {
	if o.logW > 0 {
		return o.logW, o.logH
	}
	return o.W, o.H
}

func (o *Output) onEvent(e *Event) {
	switch e.Op {
	case 0: // geometry
		for range 5 {
			e.Uint()
		}
		_, _ = e.String(), e.String()
		o.Transform = e.Int()
	case 1: // mode
		if e.Uint()&1 != 0 {
			o.W, o.H = int(e.Int()), int(e.Int())
		}
	case 4:
		o.Name = e.String()
	}
}

func (c *Conn) onDisplay(e *Event) {
	switch e.Op {
	case 0:
		obj, code, msg := e.Uint(), e.Uint(), e.String()
		c.fail(fmt.Errorf("wayland protocol error on object %d (code %d): %s", obj, code, msg))
	case 1:
		id := e.Uint()
		c.mu.Lock()
		delete(c.handlers, id)
		c.freeIDs = append(c.freeIDs, id)
		c.mu.Unlock()
	}
}

// Bind binds a singleton global at up to maxVer.
func (c *Conn) Bind(iface string, maxVer uint32, h handler) (uint32, error) {
	g, ok := c.Globals[iface]
	if !ok {
		return 0, fmt.Errorf("compositor does not offer %s", iface)
	}
	return c.bind(g, iface, maxVer, h), nil
}

func (c *Conn) bind(g Global, iface string, maxVer uint32, h handler) uint32 {
	id := c.NewID(h)
	c.Send(c.registry, 0, nil, g.Name, iface, min(g.Version, maxVer), id)
	return id
}

// NewID allocates a client object whose events go to h (which may be nil).
// Handlers run on the reader goroutine and must not block.
func (c *Conn) NewID(h handler) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	var id uint32
	if n := len(c.freeIDs); n > 0 {
		id, c.freeIDs = c.freeIDs[n-1], c.freeIDs[:n-1]
	} else {
		id = c.nextID
		c.nextID++
	}
	if h == nil {
		h = func(*Event) {}
	}
	c.handlers[id] = h
	return id
}

// Send writes one request. Args may be uint32, int32, int or string; fds go out of band.
func (c *Conn) Send(obj uint32, op uint16, fds []int, args ...any) error {
	b := make([]byte, 8, 64)
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			b = binary.NativeEndian.AppendUint32(b, v)
		case int32:
			b = binary.NativeEndian.AppendUint32(b, uint32(v))
		case int:
			b = binary.NativeEndian.AppendUint32(b, uint32(int32(v)))
		case string:
			b = binary.NativeEndian.AppendUint32(b, uint32(len(v)+1))
			b = append(append(b, v...), 0)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		default:
			panic(fmt.Sprintf("wl: unsupported argument type %T", a))
		}
	}
	binary.NativeEndian.PutUint32(b, obj)
	binary.NativeEndian.PutUint32(b[4:], uint32(len(b))<<16|uint32(op))
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, err := c.sock.WriteMsgUnix(b, oob, nil)
	return err
}

// Sync round-trips, so every earlier request has been processed when it returns.
func (c *Conn) Sync() error {
	ch := make(chan struct{})
	id := c.NewID(func(*Event) { close(ch) })
	if err := c.Send(1, 0, nil, id); err != nil {
		return err
	}
	select {
	case <-ch:
		return nil
	case <-c.done:
		return c.err
	}
}

func (c *Conn) Done() <-chan struct{} { return c.done }
func (c *Conn) Err() error            { <-c.done; return c.err }
func (c *Conn) Close()                { c.sock.Close() }

func (c *Conn) fail(err error) {
	select {
	case <-c.done:
	default:
		c.err = err
		close(c.done)
	}
}

// TakeFD returns the file that belongs to the event being handled. The caller closes it.
func (c *Conn) TakeFD() (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.fds) == 0 {
		return 0, errors.New("the event came without its file")
	}
	fd := c.fds[0]
	c.fds = c.fds[1:]
	return fd, nil
}

func (c *Conn) readLoop() {
	oob := make([]byte, 1024)
	buf := make([]byte, 0, 1<<16)
	tmp := make([]byte, 1<<15)
	for {
		n, extra, _, _, err := c.sock.ReadMsgUnix(tmp, oob)
		if err == nil && n == 0 {
			err = io.EOF
		}
		if err != nil {
			c.fail(fmt.Errorf("wayland connection closed: %w", err))
			return
		}
		buf = append(buf, tmp[:n]...)
		if msgs, err := syscall.ParseSocketControlMessage(oob[:extra]); err == nil {
			for _, m := range msgs {
				if fds, err := syscall.ParseUnixRights(&m); err == nil {
					c.mu.Lock()
					c.fds = append(c.fds, fds...)
					c.mu.Unlock()
				}
			}
		}
		off := 0
		for len(buf)-off >= 8 {
			id := binary.NativeEndian.Uint32(buf[off:])
			w := binary.NativeEndian.Uint32(buf[off+4:])
			size := int(w >> 16)
			if size < 8 || len(buf)-off < size {
				break
			}
			c.mu.Lock()
			h := c.handlers[id]
			c.mu.Unlock()
			if h != nil {
				h(&Event{Op: uint16(w), data: buf[off+8 : off+size]})
			}
			off += size
		}
		buf = append(buf[:0], buf[off:]...)
	}
}

// Memfd returns an mmapped anonymous shared file. The caller closes fd after sending it.
func Memfd(size int) (fd int, mem []byte, err error) {
	f, err := os.CreateTemp(os.Getenv("XDG_RUNTIME_DIR"), "swoop-shm-")
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	os.Remove(f.Name())
	if err := f.Truncate(int64(size)); err != nil {
		return 0, nil, err
	}
	if fd, err = syscall.Dup(int(f.Fd())); err != nil {
		return 0, nil, err
	}
	mem, err = syscall.Mmap(fd, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	return fd, mem, err
}
