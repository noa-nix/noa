package assist

import (
	"context"
	"slices"
	"strings"
	"sync"
)

// ahead evaluates the configuration while the AI is still writing its answer.
type ahead struct {
	sum  [32]byte // of the files it works on
	stop context.CancelFunc
	done chan struct{}
	drv  string
	err  error
}

func (a *ahead) end() {
	if a != nil {
		a.stop()
		<-a.done
	}
}

// Close ends what still runs in the background.
func (s *Session) Close() {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.ahead.end()
	s.ahead = nil
}

// change lets the AI change a file. Nothing may read the copy meanwhile, so an
// evaluation of the state before ends, and one of the new state begins.
func (s *Session) change(ctx context.Context, do func() error) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.ahead.end()
	s.ahead = nil
	if err := do(); err != nil {
		return err
	}
	files, err := s.Copy.Changes()
	if err != nil || len(files) == 0 {
		return nil // the check will tell
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	a := &ahead{sum: fingerprint(files), stop: stop, done: make(chan struct{})}
	s.ahead = a
	go func() {
		defer close(a.done)
		a.drv, a.err = s.evalSystem(ctx, files)
	}()
	return nil
}

// evaluated waits for the evaluation in the background, if it is about the
// files with this sum.
func (s *Session) evaluated(ctx context.Context, sum [32]byte) (drv string, ok bool, err error) {
	s.changing.Lock()
	a := s.ahead
	s.changing.Unlock()
	if a == nil || a.sum != sum {
		return "", false, nil
	}
	select {
	case <-a.done:
		return a.drv, true, a.err
	case <-ctx.Done():
		return "", true, ctx.Err()
	}
}

// Warm makes the lists for searching, so that the next request does not have to
// wait for them.
func (s *Session) Warm(ctx context.Context) {
	// Errors do not matter: it only takes longer the next time
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = s.packages(ctx) })
	wg.Go(func() { _, _ = s.allOptions(ctx) })
	wg.Wait()
}

// quiet marks a context of work that the user does not wait for.
type quiet struct{}

// Quiet makes Warm say nothing.
func Quiet(ctx context.Context) context.Context { return context.WithValue(ctx, quiet{}, true) }

// LookUp collects what the AI would otherwise ask for one by one before it
// installs or removes these programs.
func (s *Session) LookUp(ctx context.Context, words []string) string {
	const packages, options, lines = 6, 12, 25
	s.Warm(ctx)
	var b strings.Builder
	b.WriteString("[Message from noa, not from the user] noa already looked this up. Search only for what is missing.\n")
	part := func(title string, found []string, most int) {
		if len(found) > 0 {
			b.WriteString("\n" + title + ":\n" + strings.Join(found[:min(len(found), most)], "\n") + "\n")
		}
	}
	names := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return len(w) < 2 || filler[strings.ToLower(w)] })
	for _, w := range names[:min(len(names), 5)] {
		if out, err := s.searchPackages(ctx, map[string]string{"query": w}); err == nil {
			part("Packages for "+w, strings.Split(strings.TrimSpace(out), "\n"), packages)
		}
		if all, err := s.allOptions(ctx); err == nil {
			var found []string
			for n, o := range all {
				if at := strings.Split(n, "."); len(at) == 3 && at[2] == "enable" && strings.Contains(strings.ToLower(at[1]), strings.ToLower(w)) {
					found = append(found, n+": "+strings.ReplaceAll(o.Description, "\n", " "))
				}
			}
			slices.Sort(found)
			part("Modules for "+w, found, options)
		}
		if out, err := s.searchFiles(ctx, map[string]string{"text": w}); err == nil && out != "" {
			part("Lines of the configuration with "+w, strings.Split(out, "\n"), lines)
		}
	}
	var lists []string
	for _, text := range []string{"systemPackages", "home.packages"} {
		if out, err := s.searchFiles(ctx, map[string]string{"text": text}); err == nil && out != "" {
			lists = append(lists, strings.Split(out, "\n")...)
		}
	}
	part("Lists of programs in the configuration", lists, lines)
	return clip(s.redact(b.String()))
}
