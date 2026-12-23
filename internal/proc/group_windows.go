package proc

import (
	"os/exec"
	"strconv"
)

// Windows is supported for development only.
func setGroup(*exec.Cmd)     {}
func terminateGroup(pid int) { killGroup(pid) }
func killGroup(pid int)      { _ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run() }
