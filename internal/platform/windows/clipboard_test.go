//go:build windows

package windows

import (
	"runtime"
	"slices"
	"testing"
)

func clipNow(t *testing.T) ([]clip, bool) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !openClip() {
		t.Skip("another program has the clipboard")
	}
	defer closeClipboard.Call()
	all, ok := saveClip()
	return slices.DeleteFunc(all, func(c clip) bool { return slices.Contains(private(), c.format) }), ok
}

func same(a, b clip) bool { return a.format == b.format && slices.Equal(a.data, b.data) }

// What was on the clipboard is there again, whatever it was. It says nothing of what it was.
func TestLend(t *testing.T) {
	before, ok := clipNow(t)
	d := &device{}
	const text = "Grüße \U0001F600 lent"
	giveBack, lent := d.Lend(text)
	if lent != ok {
		t.Fatalf("lent: %v, though what is there can be given back: %v", lent, ok)
	}
	if !lent {
		t.Skip("the clipboard holds something that cannot be given back, and was left alone")
	}
	got := (*overlay)(nil).Clipboard()
	giveBack()
	if got != text {
		t.Errorf("lent %q", got)
	}
	if after, _ := clipNow(t); !slices.EqualFunc(before, after, same) {
		t.Errorf("%d kinds of content before, %d after, or not the same", len(before), len(after))
	}

	// What the user copies meanwhile stays.
	outer, lent := d.Lend("first")
	if !lent {
		t.Skip("in use")
	}
	defer func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if openClip() {
			fill(before)
			closeClipboard.Call()
		}
	}()
	if _, lent := d.Lend("second"); !lent {
		t.Skip("in use")
	}
	outer()
	if s := (*overlay)(nil).Clipboard(); s != "second" {
		t.Error("took away what was copied since")
	}
}
