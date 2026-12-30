package assist

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStateNoticesEveryChange(t *testing.T) {
	s := session(t)
	seen := map[string]bool{}
	for _, name := range []string{"", "host.nix", "secrets/a.nix"} {
		if name != "" {
			if err := os.WriteFile(filepath.Join(s.Copy.Dir, name), []byte("changed"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		a, err := s.State()
		if b, _ := s.State(); err != nil || a != b || seen[a] {
			t.Errorf("%s: %s %s %v", name, a, b, err)
		}
		seen[a] = true
	}
}

func TestRestore(t *testing.T) {
	s := session(t)
	drv := filepath.Join(t.TempDir(), "x.drv")
	if err := os.WriteFile(drv, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(t.Context(), map[string][]byte{"flake.lock": []byte("{}"), "host.nix": []byte("new")}, drv); err != nil {
		t.Fatal(err)
	}
	files, err := s.Copy.Changes()
	if err != nil || len(files) != 2 || !s.byNOA(files) {
		t.Errorf("%+v %v", files, err)
	}
	if got, err := s.system(t.Context(), files); got != drv || err != nil {
		t.Errorf("evaluated again: %q %v", got, err)
	}
	for _, name := range []string{"../x.nix", "secrets/a.nix"} {
		if s.Restore(t.Context(), map[string][]byte{name: nil}, drv) == nil {
			t.Errorf("%s was written", name)
		}
	}
}
