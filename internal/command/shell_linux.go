package command

import "os/exec"

const shellName = "bash"

// shell reads none of the user's startup files, where an alias could change what a
// command means.
func shell(command string) (string, []string) {
	if b, err := exec.LookPath("bash"); err == nil {
		return b, []string{"--noprofile", "--norc", "-c", command}
	}
	return "/bin/sh", []string{"-c", command}
}
