package proc

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A program that asks on the terminal would be suspended there, because noa
// has the terminal, and would wait forever.
func TestProgramsCannotReachTheTerminal(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "sh", "-c", "cat /proc/$$/stat; echo prompt=$GIT_TERMINAL_PROMPT")
	Contain(cmd)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	// pid (name) state ppid pgrp session
	if f := strings.Fields(string(out)); f[0] != f[5] || !strings.Contains(string(out), "prompt=0") {
		t.Errorf("not in its own session: %s", out)
	}
}

func TestSuspendedProgramsStopAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pid := t.TempDir() + "/pid"
	// Like nix waiting for git: both are suspended, and nothing stops the inner one
	cmd := exec.CommandContext(ctx, "sh", "-c", `sh -c 'trap "" TERM; echo $$ > `+pid+`.new; mv `+pid+`.new `+pid+`; sleep 30; sleep 30' & sleep 0.1; kill -STOP 0; wait`)
	Contain(cmd)
	cmd.Stdout = &strings.Builder{} // is held open by the grandchild
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var child int
	for child == 0 {
		time.Sleep(10 * time.Millisecond)
		data, _ := os.ReadFile(pid)
		child, _ = strconv.Atoi(strings.TrimSpace(string(data)))
	}
	time.Sleep(200 * time.Millisecond)
	began := time.Now()
	cancel()
	_ = cmd.Wait()
	if d := time.Since(began); d > 4*time.Second {
		t.Errorf("took %s", d)
	}
	for range 100 {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(child) + "/stat")
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(child, syscall.SIGKILL)
	t.Error("the grandchild still runs")
}
