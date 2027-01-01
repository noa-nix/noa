package assist

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/release"
)

// Own is a package that the configuration defines itself.
type Own struct {
	*release.Package
	New        string // the newest version, if it is newer
	Updated    bool
	Failed     string // why it stays at the old version
	Unanswered bool   // GitHub did not tell its versions
	Unused     bool   // this computer does not have it
	fakes      []string
}

// Held reports whether a note in its file is why it was not updated.
func (o *Own) Held() bool { return o.New != "" && !o.Updated && o.Failed == "" && !o.Unused }

// Tags lists the tags of a public repository.
func Tags(ctx context.Context, address string) ([]string, error) {
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: "origin", URLs: []string{address}})
	refs, err := remote.ListContext(ctx, &git.ListOptions{})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range refs {
		if r.Name().IsTag() {
			out = append(out, r.Name().Short())
		}
	}
	return out, nil
}

// FindPackages returns the packages of the configuration by name, and which of
// them have a newer release.
func (s *Session) FindPackages(ctx context.Context) ([]*Own, error) {
	files, err := s.Repo.Files()
	if err != nil {
		return nil, err
	}
	var out []*Own
	for _, f := range files {
		if !strings.HasSuffix(f, ".nix") || s.Repo.Protected(f) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.Copy.Dir, f))
		if err != nil {
			continue // such as a broken link
		}
		if p := release.Parse(f, data); p != nil {
			out = append(out, &Own{Package: p})
		}
	}
	each(out, func(o *Own) {
		if o.Why != "" {
			return
		}
		tags, err := s.Tags(ctx, o.Repo)
		if err != nil {
			o.Why, o.Unanswered = lang.T("no answer from GitHub"), true
			return
		}
		o.New = o.Newest(tags)
	})
	// What the running system does not contain belongs to another computer
	if paths, err := s.Run.Run(ctx, nil, "nix-store", "-qR", "/run/current-system"); err == nil && paths != "" {
		have := strings.Fields(paths)
		for _, o := range out {
			o.Unused = !slices.ContainsFunc(have, func(p string) bool { return o.is(p, o.Version) })
		}
	}
	slices.SortFunc(out, func(a, b *Own) int { return strings.Compare(a.Name, b.Name) })
	return out, ctx.Err()
}

// is reports whether a store path is the package in this version.
func (o *Own) is(path, version string) bool {
	n := nix.Name(path)
	return n == o.Name+"-"+version || strings.HasSuffix(n, "-"+o.Name+"-"+version)
}

func each(all []*Own, do func(*Own)) {
	var wg sync.WaitGroup
	for _, o := range all {
		wg.Go(func() { do(o) })
	}
	wg.Wait()
}

func (s *Session) put(o *Own, text []byte) error {
	s.own[o.File] = text
	return os.WriteFile(filepath.Join(s.Copy.Dir, o.File), text, 0o600)
}

// UpdatePackages moves the packages to their newest version and builds them.
// One that does not work gets its old version back.
func (s *Session) UpdatePackages(ctx context.Context, all []*Own, t func(*Own) *nix.Tracker) error {
	for _, o := range all {
		o.Unused = false // asked for, so find out for sure
	}
	old, texts := map[*Own][]byte{}, make(map[*Own][]byte, len(all))
	var mu sync.Mutex
	for _, o := range all {
		data, err := os.ReadFile(filepath.Join(s.Copy.Dir, o.File))
		if err != nil {
			return err
		}
		old[o] = data
	}
	what := func(all []*Own) string {
		var out []string
		for _, o := range all {
			out = append(out, o.Name+" "+o.New)
		}
		return strings.Join(out, ", ")
	}
	s.Notify(lang.F("Fetching %s", what(all)))
	each(all, func(o *Own) {
		out, err := s.Run.Run(ctx, nil, "nix", "store", "prefetch-file", "--unpack", "--json", o.Archive(o.New))
		var got struct{ Hash string }
		if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Hash == "" {
			o.Failed = lang.T("its sources could not be downloaded")
			return
		}
		mu.Lock()
		defer mu.Unlock()
		texts[o], o.fakes = o.Update(o.New, got.Hash)
	})
	left := func() []*Own {
		return slices.DeleteFunc(slices.Clone(all), func(o *Own) bool { return o.Failed != "" || o.Unused })
	}
	// Whatever is not finished in the end goes back
	defer func() {
		for _, o := range all {
			if !o.Updated {
				_ = s.put(o, old[o])
			}
		}
	}()
	for _, o := range left() {
		if err := s.put(o, texts[o]); err != nil {
			return err
		}
	}

	// The first round finds out the checksums, the second builds
	for round := range 2 {
		if round == 0 && !slices.ContainsFunc(left(), func(o *Own) bool { return len(o.fakes) > 0 }) {
			continue
		}
		if len(left()) == 0 {
			return ctx.Err()
		}
		s.Notify(lang.F("Fitting in %s", what(left())))
		drvs, err := s.derivations(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			for _, o := range left() {
				o.Failed = lang.T("the configuration does not work with it")
			}
			return nil
		}
		if round == 0 {
			s.Notify(lang.T("Fetching what they need"))
		} else {
			s.Notify(lang.F("Building %s", what(left())))
		}
		each(left(), func(o *Own) {
			var mine []string
			for _, d := range drvs {
				if o.is(d, o.New) {
					mine = append(mine, d+"^*")
				}
			}
			if len(mine) == 0 {
				o.Unused = true
				return
			}
			if round == 0 && len(o.fakes) == 0 {
				return
			}
			tracker := t(o)
			_, err := s.logged(ctx, tracker, append([]string{"build", "--no-link", "--keep-going"}, mine...)...)
			if round == 1 {
				if o.Updated = err == nil; err != nil {
					o.Failed = lang.T("it could not be built")
				}
				return
			}
			mu.Lock()
			text := string(texts[o])
			mu.Unlock()
			for _, f := range tracker.Failures {
				if f.Hash != nil && slices.Contains(o.fakes, f.Hash.Specified) {
					text = strings.ReplaceAll(text, f.Hash.Specified, f.Hash.Got)
				}
			}
			for _, fake := range o.fakes {
				if strings.Contains(text, fake) {
					o.Failed = lang.T("its dependencies could not be downloaded")
					return
				}
			}
			mu.Lock()
			defer mu.Unlock()
			texts[o] = []byte(text)
			if err := s.put(o, texts[o]); err != nil {
				o.Failed = err.Error()
			}
		})
		for _, o := range all { // must not break the others in the next round
			if o.Failed != "" || o.Unused {
				if err := s.put(o, old[o]); err != nil {
					return err
				}
			}
		}
	}
	return ctx.Err()
}

// derivations lists everything the system in the copy consists of.
func (s *Session) derivations(ctx context.Context) ([]string, error) {
	files, err := s.Copy.Changes()
	if err != nil {
		return nil, err
	}
	if !s.byNOA(files) {
		return nil, errors.New("there are other changes")
	}
	drv, err := s.system(ctx, files)
	if err != nil {
		return nil, err
	}
	out, err := s.Run.Run(ctx, nil, "nix-store", "-qR", drv)
	return strings.Fields(out), err
}
