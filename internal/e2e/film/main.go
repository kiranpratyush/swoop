//go:build linux

// Command film records a Wayland monitor at 30 frames a second until it is interrupted. It
// prints the time of the first frame, so that sound can be laid under it.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"time"

	"swoop/internal/platform/linux"
)

func main() {
	if err := film(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "film:", err)
		os.Exit(1)
	}
}

func film(to string) error {
	sys, err := linux.Open()
	if err != nil {
		return err
	}
	d, err := sys.Display("")
	if err != nil {
		return err
	}
	w, h := d.Size()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if _, err := d.Grab(ctx); err != nil {
		return err
	}
	c := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "rawvideo", "-pix_fmt", "bgr0", "-s", fmt.Sprintf("%dx%d", w, h), "-r", "30", "-i", "-",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "12", "-pix_fmt", "yuv420p", to)
	c.Stderr = os.Stderr
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	start := time.Now()
	fmt.Println(start.UnixMilli())
	for n := 0; ctx.Err() == nil; {
		f, err := d.Grab(ctx)
		if err != nil {
			break
		}
		for due := int(time.Since(start)*30/time.Second) + 1; n < due; n++ { // a late frame fills the gap
			if _, err := in.Write(f.Pix[:h*f.Stride]); err != nil {
				return err
			}
		}
		time.Sleep(time.Until(start.Add(time.Duration(n) * time.Second / 30)))
	}
	in.Close()
	return c.Wait()
}
