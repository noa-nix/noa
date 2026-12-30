package assist

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/noa-nix/noa/internal/nix"
)

// State identifies the configuration in the copy, including encrypted files.
func (s *Session) State() (string, error) {
	head, err := s.Repo.Head()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %q\n", head, s.Host, s.Inputs)
	err = filepath.WalkDir(s.Copy.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if err == nil && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		rel, err := filepath.Rel(s.Copy.Dir, p)
		if err != nil {
			return err
		}
		var data []byte
		if d.Type().IsRegular() {
			data, err = os.ReadFile(p)
		} else {
			var to string
			to, err = os.Readlink(p)
			data = []byte(to)
		}
		fmt.Fprintf(h, "%q %d\n", rel, len(data))
		h.Write(data)
		return err
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

// Restore repeats an update that noa made earlier in this same configuration,
// with the evaluated system if it is still there.
func (s *Session) Restore(ctx context.Context, files map[string][]byte, drv string) error {
	for name, data := range files {
		if name == s.Repo.Lock() {
			for _, dir := range []string{s.Copy.Dir, s.base} {
				if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
					return err
				}
			}
			continue
		}
		p, err := s.resolve(name, true)
		if err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			return err
		}
		s.own[name] = data
	}
	if _, err := os.Stat(drv); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	changes, err := s.Copy.Changes()
	if err != nil {
		return err
	}
	s.lastDrv, s.lastSum = drv, fingerprint(changes)
	return ctx.Err()
}

// BuildAndKeep builds the checked system and protects it from the garbage
// collection with a link.
func (s *Session) BuildAndKeep(ctx context.Context, c *Checked, link string) (string, error) {
	return s.logged(ctx, nix.NewTracker(), "build", "--out-link", link, "--print-out-paths", c.Drv+"^out")
}
