package nix

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"

	"github.com/noa-nix/noa/internal/proc"
)

// Runner starts external programs. Tests replace it.
type Runner interface {
	// Run returns stdout and passes each line of stderr to onLine, if set.
	Run(ctx context.Context, onLine func(string), name string, args ...string) (string, error)
}

// Exec runs programs for real.
type Exec struct{}

type envKey struct{}

// WithEnv adds variables to the programs run with this context. Unlike
// arguments, other users cannot see them.
func WithEnv(ctx context.Context, vars ...string) context.Context {
	return context.WithValue(ctx, envKey{}, append(Env(ctx), vars...))
}

// Env returns the variables added by WithEnv.
func Env(ctx context.Context) []string {
	vars, _ := ctx.Value(envKey{}).([]string)
	return slices.Clone(vars)
}

// withFlakes turns on what noa needs of Nix. It is off by default in NixOS.
func withFlakes(env []string) []string {
	const name = "NIX_CONFIG="
	conf := ""
	for _, kv := range env { // the last one counts
		if v, ok := strings.CutPrefix(kv, name); ok {
			conf = v + "\n"
		}
	}
	return append(env, name+conf+"extra-experimental-features = nix-command flakes")
}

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
	proc.Contain(cmd)
	cmd.Env = withFlakes(append(cmd.Env, Env(ctx)...))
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
