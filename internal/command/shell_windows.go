package command

const shellName = "Windows PowerShell"

// shell reads none of the user's startup files, where an alias could change what a
// command means.
func shell(command string) (string, []string) {
	return "powershell.exe", []string{"-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; " + command}
}
