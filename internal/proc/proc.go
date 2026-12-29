// Package proc runs other programs so that they cannot get in the way.
package proc

import (
	"os/exec"
	"syscall"
	"time"
)

// Contain cuts a program off from the terminal and makes it stop quickly, with
// everything it started, when its context ends.
func Contain(cmd *exec.Cmd) {
	// In its own session Ctrl-C reaches noa alone, and a program that wants to
	// ask for a login fails. With the terminal it would be suspended instead,
	// because noa is using it, and wait forever.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0",
		// Git otherwise waits forever for a server that stops answering
		"GIT_HTTP_LOW_SPEED_LIMIT=1", "GIT_HTTP_LOW_SPEED_TIME=30")
	const grace = 2 * time.Second
	cmd.WaitDelay = grace
	cmd.Cancel = func() error {
		group := -cmd.Process.Pid
		time.AfterFunc(grace, func() { _ = syscall.Kill(group, syscall.SIGKILL) })
		err := syscall.Kill(group, syscall.SIGTERM)
		_ = syscall.Kill(group, syscall.SIGCONT) // a suspended one only listens then
		return err
	}
}
