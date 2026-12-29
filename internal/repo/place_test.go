package repo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLook(t *testing.T) {
	top := t.TempDir()
	flake := func(dir string) { put(t, top, dir+"/flake.nix", "{ }\n") }
	put(t, top, "channels/configuration.nix", "{ }\n")
	flake("plain")
	flake("dots/nixos")
	run(t, top, "init", "-q", "dots")
	put(t, top, "linked/configuration.nix", "{ }\n")
	for link, to := range map[string]string{"etc": "dots/nixos", "linked/flake.nix": "../plain/flake.nix"} {
		if err := os.Symlink(to, filepath.Join(top, link)); err != nil {
			t.Fatal(err)
		}
	}
	real, err := filepath.EvalSymlinks(top)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]Place{
		"channels":   {Dir: "channels", Kind: NoFlake},
		"plain":      {Dir: "plain", Kind: NoGit},
		"dots/nixos": {Dir: "dots/nixos", InGit: true},
		"etc":        {Dir: "dots/nixos", InGit: true},
		"linked":     {Dir: "plain", Kind: NoGit},
	} {
		want.Dir = filepath.Join(real, want.Dir)
		if got, err := Look(filepath.Join(top, path)); err != nil || *got != want {
			t.Errorf("%s: %+v %v", path, got, err)
		}
	}
	for _, path := range []string{"missing", "dots"} {
		if _, err := Look(filepath.Join(top, path)); err == nil || !strings.Contains(err.Error(), "no NixOS configuration") {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestSubfolder(t *testing.T) {
	r, _ := setup(t)
	sub, err := Open(filepath.Join(r.Root, "a"))
	if err != nil || sub.Root != r.Root || sub.Lock() != "a/flake.lock" || sub.Flake("/x") != "path:/x?dir=a" || r.Flake("/x") != "path:/x" {
		t.Errorf("%+v %v", sub, err)
	}
}

func TestInitAndForget(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // Git does not know the user
	t.Setenv("XDG_CONFIG_HOME", "")
	dir := t.TempDir()
	put(t, dir, "configuration.nix", "{ }\n")
	put(t, dir, "hosts/b.nix", "b\n")
	put(t, dir, "run.sh", "#!/bin/sh\n")
	put(t, dir, "wifi.nix", "secret\n")
	for name, mode := range map[string]os.FileMode{"run.sh": 0o755, "wifi.nix": 0o600} {
		if err := os.Chmod(filepath.Join(dir, name), mode); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"result": "/nix/store/x", "b.nix": "hosts/b.nix"} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	files, private, err := Candidates(dir)
	if err != nil || !slices.Equal(files, []string{"b.nix", "configuration.nix", "hosts/b.nix", "run.sh"}) || !slices.Equal(private, []string{"wifi.nix"}) {
		t.Fatal(files, private, err)
	}
	if err := (Writer{}).Init(dir, files); err != nil {
		t.Fatal(err)
	}
	if got := run(t, dir, "status", "--porcelain"); got != "?? result\n?? wifi.nix" {
		t.Errorf("%q", got)
	}
	run(t, dir, "fsck", "--strict")
	if got := run(t, dir, "-c", "alias.f=!find .git -type f ! -perm -o=r", "f"); got != "" {
		t.Errorf("others cannot read %s", got)
	}
	if got := run(t, dir, "ls-files", "-s", "run.sh"); !strings.HasPrefix(got, "100755") {
		t.Error(got)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Copy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, c.Dir, "flake.nix", "{ }\n")
	done, err := commit(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := (Writer{}).Forget(dir); err == nil {
		t.Error("removed a repository with other commits")
	}
	if err := done.Undo(); err != nil {
		t.Fatal(err)
	}
	if err := (Writer{}).Forget(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Error(err)
	}
}

func TestEncryptedFilesDoNotBecomePlainText(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, ".gitattributes", "secrets/** filter=git-crypt\n")
	put(t, dir, "secrets/token", "hello\n")
	if _, _, err := Candidates(dir); err == nil || !strings.Contains(err.Error(), "secrets/token") {
		t.Error(err)
	}
}

// An order to root goes through JSON and must do the same afterwards.
func TestOrdersSurviveTheWayToRoot(t *testing.T) {
	r, c := setup(t)
	put(t, c.Dir, "new.nix", "")
	put(t, c.Dir, "a.nix", "y\n")
	if err := os.Remove(filepath.Join(c.Dir, "a/b/c.nix")); err != nil {
		t.Fatal(err)
	}
	ch, err := c.Changes()
	if err != nil {
		t.Fatal(err)
	}
	send := func(o *order) (res *saved) {
		t.Helper()
		data, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		var there order
		if err := json.Unmarshal(data, &there); err != nil {
			t.Fatal(err)
		}
		out, err := there.carryOut()
		if err != nil {
			t.Fatal(err)
		}
		if data, err = json.Marshal(out); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	before := run(t, r.Root, "ls-files", "-s")
	done := send(&order{Do: "commit", Root: r.Root, Name: "T", Email: "t@example.invalid", Message: "x", Head: c.head, Sums: c.sums, Changes: ch})
	if got := run(t, r.Root, "show", "--format=", "--name-status", "HEAD"); got != "D\ta/b/c.nix\nM\ta.nix\nA\tnew.nix" && got != "M\ta.nix\nD\ta/b/c.nix\nA\tnew.nix" {
		t.Errorf("%q", got)
	}
	send(&order{Do: "undo", Root: r.Root, Undo: done})
	if got := run(t, r.Root, "ls-files", "-s"); got != before || run(t, r.Root, "status", "--porcelain") != "" {
		t.Errorf("%q", got)
	}
}

func TestRootDoesNotFollowOrdersOutside(t *testing.T) {
	r, c := setup(t)
	if err := os.Symlink("/etc", filepath.Join(r.Root, "etc")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../x", "/etc/x", "etc/x", ".git/hooks/pre-commit"} {
		o := &order{Do: "commit", Root: r.Root, Head: c.head, Sums: c.sums, Changes: []Change{{Path: path, After: []byte("x")}}}
		if _, err := o.carryOut(); err == nil {
			t.Error("accepted", path)
		}
	}
	data, err := json.Marshal(&order{Do: "forget", Root: r.Root})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Execute(data); err == nil || !strings.Contains(err.Error(), "belong to root") {
		t.Error(err)
	}
}
