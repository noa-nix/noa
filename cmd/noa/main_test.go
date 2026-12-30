package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("NOA_TEST_MAIN") != "" { // the test below runs noa itself
		main()
		return
	}
	os.Exit(m.Run())
}

// The private copy contains decrypted files, so it must not stay behind when
// somebody closes the terminal.
func TestNothingStaysBehind(t *testing.T) {
	asked := make(chan struct{}, 1)
	ai := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // or the server does not notice that noa is gone
		asked <- struct{}{}
		<-r.Context().Done()
	}))
	defer ai.Close()
	repo, conf := t.TempDir(), t.TempDir()
	for name, text := range map[string]string{
		filepath.Join(repo, "flake.nix"):   "{ outputs = _: { }; }",
		filepath.Join(repo, "flake.lock"):  `{"nodes":{"root":{}},"root":"root","version":7}`,
		filepath.Join(conf, "config.yaml"): "repo: " + repo + "\nhost: box\nproviders:\n  - {kind: chat, name: Fake, url: " + ai.URL + ", models: {normal: x}}\n",
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		tmp := t.TempDir()
		noa := exec.Command(os.Args[0], "a question")
		noa.Env = append(os.Environ(), "NOA_TEST_MAIN=1", "NOA_CONFIG_DIR="+conf, "TMPDIR="+tmp, "XDG_CACHE_HOME="+t.TempDir(), "XDG_STATE_HOME="+t.TempDir())
		if err := noa.Start(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-asked:
		case <-time.After(20 * time.Second):
			_ = noa.Process.Kill()
			t.Fatal("noa did not ask the AI")
		}
		_ = noa.Process.Signal(sig)
		var exit *exec.ExitError
		if err := noa.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 130 {
			t.Errorf("%v: %v", sig, err)
		}
		if left, err := os.ReadDir(tmp); err != nil || len(left) > 0 {
			t.Errorf("%v: %v stayed behind", sig, left)
		}
	}
}
