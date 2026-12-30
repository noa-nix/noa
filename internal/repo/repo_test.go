package repo

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (*Repo, *Copy) {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	run(t, dir, "config", "user.name", "T")
	run(t, dir, "config", "user.email", "t@example.invalid")
	run(t, dir, "config", "filter.lock.clean", "tr a-z n-za-m")
	run(t, dir, "config", "filter.lock.smudge", "tr n-za-m a-z")
	put(t, dir, ".gitattributes", "secrets/** filter=lock\n")
	put(t, dir, "secrets/token", "hello\n")
	put(t, dir, "flake.nix", "{ }\n")
	put(t, dir, "a/b/c.nix", "old\n")
	put(t, dir, "a.nix", "x\n")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-qm", "init")
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Copy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r, c
}

func commit(t *testing.T, c *Copy) (*Commit, error) {
	t.Helper()
	ch, err := c.Changes()
	if err != nil {
		t.Fatal(err)
	}
	return c.Commit(Writer{}, ch, "noa: test")
}

func TestCommitOnlyOwnChanges(t *testing.T) {
	r, c := setup(t)
	put(t, c.Dir, "a/b/c.nix", "new\n")
	put(t, c.Dir, "a/new.nix", "n\n")
	if err := os.Remove(filepath.Join(c.Dir, "a.nix")); err != nil {
		t.Fatal(err)
	}
	if _, err := commit(t, c); err != nil {
		t.Fatal(err)
	}
	if got := run(t, r.Root, "show", "--name-status", "--format=", "HEAD"); got != "D\ta.nix\nM\ta/b/c.nix\nA\ta/new.nix" {
		t.Errorf("commit:\n%s", got)
	}
	if got := run(t, r.Root, "status", "--short"); got != "" {
		t.Errorf("not clean: %s", got)
	}
	run(t, r.Root, "fsck", "--strict")
}

func TestUncommittedNamesTheCommands(t *testing.T) {
	text := (&Uncommitted{"/etc/nixos", "it's new.nix"}).Error()
	if !strings.Contains(text, `git -C /etc/nixos add -- 'it'\''s new.nix'`) {
		t.Error(text)
	}
}

func TestCommitted(t *testing.T) {
	r, _ := setup(t)
	put(t, r.Root, "a.nix", "mine\n")
	put(t, r.Root, "mine.nix", "mine\n")
	run(t, r.Root, "add", "mine.nix")
	if err := os.Remove(filepath.Join(r.Root, "a/b/c.nix")); err != nil {
		t.Fatal(err)
	}
	c, err := r.Copy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Committed("flake.nix", "not/there.nix"); err != nil {
		t.Error(err)
	}
	for _, p := range []string{"a.nix", "mine.nix", "a/b/c.nix"} {
		var u *Uncommitted
		if err := c.Committed("flake.nix", p); !errors.As(err, &u) || u.Path != p {
			t.Error(p, err)
		}
	}
}

func TestStagedWorkOfTheUserStaysOut(t *testing.T) {
	r, _ := setup(t)
	put(t, r.Root, "mine.nix", "mine\n")
	run(t, r.Root, "add", "mine.nix")
	c, err := r.Copy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, c.Dir, "flake.nix", "{ x = 1; }\n")
	if _, err := commit(t, c); err != nil {
		t.Fatal(err)
	}
	if got := run(t, r.Root, "show", "--name-only", "--format=", "HEAD"); got != "flake.nix" {
		t.Errorf("commit contains %q", got)
	}
	if got := run(t, r.Root, "status", "--short"); got != "A  mine.nix" {
		t.Errorf("status %q", got)
	}
}

func TestUndoRestoresEverything(t *testing.T) {
	r, c := setup(t)
	before := run(t, r.Root, "rev-parse", "HEAD")
	put(t, c.Dir, "flake.nix", "{ x = 1; }\n")
	put(t, c.Dir, "new.nix", "n\n")
	done, err := commit(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := done.Undo(); err != nil {
		t.Fatal(err)
	}
	if run(t, r.Root, "rev-parse", "HEAD") != before || run(t, r.Root, "status", "--short") != "" {
		t.Error("undo left something behind: " + run(t, r.Root, "status", "--short"))
	}
}

func TestRefusals(t *testing.T) {
	t.Run("encrypted file", func(t *testing.T) {
		r, c := setup(t)
		put(t, c.Dir, "secrets/token", "leak\n")
		if _, err := commit(t, c); err == nil || !strings.Contains(err.Error(), "encrypted") {
			t.Errorf("got %v", err)
		}
		if !r.Protected("secrets/token") || r.Protected("flake.nix") {
			t.Error("Protected is wrong")
		}
	})
	t.Run("repository moved on", func(t *testing.T) {
		r, c := setup(t)
		put(t, c.Dir, "flake.nix", "{ x = 1; }\n")
		put(t, r.Root, "a.nix", "edited meanwhile\n")
		if _, err := commit(t, c); !errors.Is(err, ErrMoved) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("uncommitted edit in the same file", func(t *testing.T) {
		r, _ := setup(t)
		put(t, r.Root, "a.nix", "my edit\n")
		c, err := r.Copy(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		put(t, c.Dir, "a.nix", "my edit\nplus noa\n")
		if _, err := commit(t, c); err == nil || !strings.Contains(err.Error(), "not committed") {
			t.Errorf("got %v", err)
		}
	})
}

func TestRevert(t *testing.T) {
	r, c := setup(t)
	put(t, c.Dir, "flake.nix", "{ x = 1; }\n")
	put(t, c.Dir, "new.nix", "n\n")
	if err := os.Remove(filepath.Join(c.Dir, "a.nix")); err != nil {
		t.Fatal(err)
	}
	first, err := commit(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = r.Copy(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	put(t, c.Dir, "flake.nix", "{ x = 2; }\n")
	second, err := commit(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Revert([]string{first.Hash.String()}); err == nil || !strings.Contains(err.Error(), "flake.nix") {
		t.Errorf("a later change to the same file must not get lost: %v", err)
	}
	ch, err := r.Revert([]string{second.Hash.String(), first.Hash.String()})
	if err != nil || len(ch) != 3 {
		t.Fatalf("%v %v", ch, err)
	}
	if c, err = r.Copy(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Commit(Writer{}, ch, "noa: undo"); err != nil {
		t.Fatal(err)
	}
	if got := run(t, r.Root, "diff", "--stat", "HEAD", "HEAD~3"); got != "" {
		t.Errorf("not as before:\n%s", got)
	}
	if got := run(t, r.Root, "status", "--short"); got != "" {
		t.Errorf("status %q", got)
	}
	run(t, r.Root, "checkout", "-q", "HEAD~3")
	run(t, r.Root, "switch", "-qc", "other")
	if _, err := r.Revert([]string{first.Hash.String()}); err == nil {
		t.Error("the commit is on another branch")
	}
}

func TestState(t *testing.T) {
	r, _ := setup(t)
	state := func() string {
		t.Helper()
		changed, ahead, err := r.State()
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(changed)
		return fmt.Sprint(changed, ahead)
	}
	if got := state(); got != "[] 0" {
		t.Errorf("an encrypted file is no change: %s", got)
	}
	remote := t.TempDir()
	run(t, remote, "init", "-q", "--bare")
	run(t, r.Root, "remote", "add", "origin", remote)
	run(t, r.Root, "push", "-qu", "origin", "main")
	run(t, r.Root, "commit", "-q", "--allow-empty", "-m", "two")
	put(t, r.Root, "a.nix", "changed\n")
	put(t, r.Root, "staged.nix", "s\n")
	run(t, r.Root, "add", "staged.nix")
	run(t, r.Root, "rm", "-q", "a/b/c.nix")
	if got := state(); got != "[a.nix a/b/c.nix staged.nix] 1" {
		t.Error(got)
	}
}
