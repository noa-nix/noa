package nix

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Runner starts external programs. Tests replace it.
type Runner interface {
	// Run returns stdout and passes each line of stderr to onLine, if set.
	Run(ctx context.Context, onLine func(string), name string, args ...string) (string, error)
}

// Exec runs programs for real.
type Exec struct{}

// Error is a command that failed.
type Error struct {
	Cmd    string
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(ansi.ReplaceAllString(e.Stderr, ""))
	if msg == "" {
		msg = e.Err.Error()
	}
	return fmt.Sprintf("%s: %s", e.Cmd, msg)
}

func (e *Error) Unwrap() error { return e.Err }

// Run implements Runner.
func (Exec) Run(ctx context.Context, onLine func(string), name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	// Own process group: Ctrl-C reaches noa alone, which then stops the group
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	var stdout, tail bytes.Buffer
	cmd.Stdout = &stdout
	pr, pw := io.Pipe()
	cmd.Stderr = pw
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := bufio.NewReader(pr)
		for {
			line, err := r.ReadString('\n')
			if line = strings.TrimRight(line, "\n"); line != "" {
				if onLine != nil {
					onLine(line)
				}
				if !strings.HasPrefix(line, "@nix ") && tail.Len() < 64<<10 {
					tail.WriteString(line + "\n")
				}
			}
			if err != nil {
				return
			}
		}
	}()
	err := cmd.Run()
	pw.Close()
	<-done
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		label := name
		if len(args) > 0 {
			label += " " + args[0]
		}
		return stdout.String(), &Error{Cmd: label, Stderr: tail.String(), Err: err}
	}
	return stdout.String(), nil
}
