package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Every tethered command lives in a job that ends when its last handle closes, which is
// when swoop ends, however that happens.
var (
	mu   sync.Mutex
	jobs = map[*exec.Cmd]windows.Handle{}
)

func tether(c *exec.Cmd) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	var limit windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limit.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limit)), uint32(unsafe.Sizeof(limit))); err != nil {
		windows.CloseHandle(job)
		return err
	}
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	if err := c.Start(); err != nil {
		windows.CloseHandle(job)
		return err
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(c.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, p)
		windows.CloseHandle(p)
	}
	if err != nil {
		c.Process.Kill()
		c.Wait()
		windows.CloseHandle(job)
		return fmt.Errorf("tethering %s: %w", c.Path, err)
	}
	mu.Lock()
	jobs[c] = job
	mu.Unlock()
	return nil
}

func kill(c *exec.Cmd) {
	mu.Lock()
	defer mu.Unlock()
	if job, ok := jobs[c]; ok {
		windows.TerminateJobObject(job, 1)
		windows.CloseHandle(job)
		delete(jobs, c)
	}
}

// A named event of this session carries each word.
func event(word string) *uint16 {
	p, _ := windows.UTF16PtrFromString(`Local\swoop-` + word)
	return p
}

func tell(word string) error {
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, event(word))
	if err != nil {
		return errors.New("swoop is not running")
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}

func listen(heard func(string)) (func(), error) {
	words := []string{Stop, Mute, Type, Halt}
	var hs []windows.Handle
	for _, w := range words {
		h, err := windows.CreateEvent(nil, 0, 0, event(w))
		if h == 0 {
			return nil, err
		}
		hs = append(hs, h)
	}
	over, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	hs = append(hs, over)
	go func() {
		for {
			i, err := windows.WaitForMultipleObjects(hs, false, windows.INFINITE)
			if err != nil || int(i) >= len(words) {
				for _, h := range hs {
					windows.CloseHandle(h)
				}
				return
			}
			heard(words[i])
		}
	}()
	c := make(chan os.Signal, 4)
	signal.Notify(c, os.Interrupt)
	go func() {
		for range c {
			heard(Stop)
		}
	}()
	return func() { signal.Stop(c); windows.SetEvent(over) }, nil
}

// parents returns a way to look up parents; 0 is none.
func parents() func(pid int) int {
	all := map[int]int{}
	if snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0); err == nil {
		defer windows.CloseHandle(snap)
		e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
		for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
			all[int(e.ProcessID)] = int(e.ParentProcessID)
		}
	}
	return func(pid int) int { return all[pid] }
}
