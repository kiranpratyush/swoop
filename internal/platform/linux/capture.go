//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"

	"swoop/internal/platform/linux/wl"
	"swoop/internal/screen"
)

type buffer struct {
	id  uint32
	mem []byte
}

type capturer struct {
	c      *wl.Conn
	mgr    uint32
	out    *wl.Output
	bufs   [3]buffer
	next   int
	w, h   int
	stride int
	format uint32
}

func newCapturer(c *wl.Conn, out *wl.Output) (*capturer, error) {
	if out.Transform != 0 {
		return nil, fmt.Errorf("output %s is rotated, which is not supported yet", out.Name)
	}
	mgr, err := c.Bind("zwlr_screencopy_manager_v1", 3, nil)
	if err != nil {
		return nil, err
	}
	return &capturer{c: c, mgr: mgr, out: out}, nil
}

func (s *capturer) alloc(format uint32, w, h, stride int) error {
	for i := range s.bufs {
		if b := &s.bufs[i]; b.id != 0 {
			s.c.Send(b.id, 0, nil)
			syscall.Munmap(b.mem)
			*b = buffer{}
		}
	}
	for i := range s.bufs {
		size := stride * h
		fd, mem, err := wl.Memfd(size)
		if err != nil {
			return err
		}
		pool := s.c.NewID(nil)
		s.c.Send(s.c.Shm, 0, []int{fd}, pool, size)
		id := s.c.NewID(nil)
		s.c.Send(pool, 0, nil, id, 0, w, h, stride, format)
		s.c.Send(pool, 1, nil)
		syscall.Close(fd)
		s.bufs[i] = buffer{id, mem}
	}
	s.format, s.w, s.h, s.stride = format, w, h, stride
	return nil
}

// Grab copies the output's current contents.
func (s *capturer) Grab(ctx context.Context) (*screen.Frame, error) {
	type info struct {
		format       uint32
		w, h, stride int
	}
	offered := make(chan info, 4)
	result := make(chan bool, 2)
	var inverted bool
	frame := s.c.NewID(func(e *wl.Event) {
		switch e.Op {
		case 0:
			select {
			case offered <- info{e.Uint(), int(e.Uint()), int(e.Uint()), int(e.Uint())}:
			default:
			}
		case 1:
			inverted = e.Uint()&1 != 0
		case 2:
			result <- true
		case 3:
			result <- false
		}
	})
	defer s.c.Send(frame, 1, nil)
	if err := s.c.Send(s.mgr, 0, nil, frame, 0, s.out.ID); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	wait := func() error {
		select {
		case <-s.c.Done():
			return s.c.Err()
		case <-ctx.Done():
			return fmt.Errorf("screen capture: %w", ctx.Err())
		}
	}
	var in info
	select {
	case in = <-offered:
	case <-result:
		return nil, errors.New("compositor refused the screen capture")
	case <-s.c.Done():
		return nil, wait()
	case <-ctx.Done():
		return nil, wait()
	}
	var rgb bool
	switch in.format {
	case 0, 1: // ARGB8888, XRGB8888: B,G,R,X in memory
	case 0x34324241, 0x34324258: // AB24, XB24: R,G,B,X in memory
		rgb = true
	default:
		return nil, fmt.Errorf("unsupported capture format %#x (10-bit output?)", in.format)
	}
	if in.format != s.format || in.w != s.w || in.h != s.h || in.stride != s.stride || s.bufs[0].id == 0 {
		if err := s.alloc(in.format, in.w, in.h, in.stride); err != nil {
			return nil, err
		}
	}
	b := s.bufs[s.next]
	s.next = (s.next + 1) % len(s.bufs)
	s.c.Send(frame, 0, nil, b.id)
	select {
	case ok := <-result:
		if !ok {
			return nil, errors.New("compositor failed the screen capture")
		}
	case <-s.c.Done():
		return nil, wait()
	case <-ctx.Done():
		return nil, wait()
	}
	f := &screen.Frame{Pix: b.mem, W: in.w, H: in.h, Stride: in.stride, RGB: rgb}
	if inverted {
		flip(f)
	}
	return f, nil
}

func flip(f *screen.Frame) {
	tmp := make([]byte, f.Stride)
	for a, b := 0, f.H-1; a < b; a, b = a+1, b-1 {
		ra, rb := f.Pix[a*f.Stride:][:f.Stride], f.Pix[b*f.Stride:][:f.Stride]
		copy(tmp, ra)
		copy(ra, rb)
		copy(rb, tmp)
	}
}
