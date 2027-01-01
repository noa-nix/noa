package assist

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/noa-nix/noa/internal/lang"
	"github.com/noa-nix/noa/internal/nix"
	"github.com/noa-nix/noa/internal/repo"
)

// Evaluating a configuration can read all of its files, encrypted ones too,
// and can open network connections. What the AI wrote is therefore evaluated
// without a network until the user approves it.

// Sockets through which a program without a network can still have names
// looked up. A name can carry data to whoever answers for its domain.
var lookupSockets = []string{"/run/nscd", "/run/systemd/resolve", "/run/dbus", "/run/avahi-daemon", "/run/user"}

// isolated wraps a command so that it has no network.
func isolated(args ...string) ([]string, error) {
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, errors.New(lang.T("bubblewrap (bwrap) is missing; without it noa cannot safely check what the AI wrote"))
	}
	out := []string{bin, "--dev-bind", "/", "/", "--unshare-net", "--die-with-parent"}
	for _, d := range lookupSockets {
		if _, err := os.Stat(d); err == nil {
			out = append(out, "--tmpfs", d)
		}
	}
	return append(append(out, "--"), args...), nil
}

// byNOA reports whether noa's own update is the only change: newer inputs, and
// packages in which it replaced nothing but the version and the checksums.
func (s *Session) byNOA(files []repo.Change) bool {
	return !slices.ContainsFunc(files, func(f repo.Change) bool {
		own, ok := s.own[f.Path]
		return f.Path != s.Repo.Lock() && (!ok || f.After == nil || !bytes.Equal(own, f.After))
	})
}

// eval evaluates part of the configuration in the copy.
func (s *Session) eval(ctx context.Context, files []repo.Change, attr string, flags ...string) (string, error) {
	args := append([]string{"nix", "eval", "--no-write-lock-file"}, flags...)
	args = append(args, attr)
	if !s.byNOA(files) {
		if err := s.fetchInputs(ctx); err != nil {
			return "", err
		}
		// Builds started by the evaluation would run in the Nix daemon, which
		// has a network. The flake must not switch that back on.
		args = append(args, "--option", "allow-import-from-derivation", "false", "--option", "accept-flake-config", "false")
		var err error
		if args, err = isolated(args...); err != nil {
			return "", err
		}
	}
	return s.Run.Run(ctx, nil, args[0], args[1:]...)
}

// fetchInputs gets the inputs of the unchanged configuration, because the
// isolated evaluation cannot.
func (s *Session) fetchInputs(ctx context.Context) error {
	s.fetching.Lock()
	defer s.fetching.Unlock()
	if s.fetched {
		return nil
	}
	args := []string{"flake", "archive", "--json", "--no-write-lock-file", s.Repo.Flake(s.base)}
	if len(s.Inputs) > 0 { // the others may be out of reach for this computer
		args = []string{"eval", "--json", "--impure", "--expr", fetchExpr(s.Repo.Flake(s.base), s.Inputs)}
	}
	_, err := s.Run.Run(ctx, nil, "nix", args...)
	s.fetched = err == nil
	return err
}

// fetchExpr is a Nix expression that fetches the named inputs, with their own.
func fetchExpr(flake string, inputs []string) string {
	var names strings.Builder
	for _, n := range inputs {
		fmt.Fprintf(&names, " %q", n)
	}
	return fmt.Sprintf(`let
  all = i: [ "${i.outPath}" ] ++ builtins.concatMap all (builtins.attrValues (i.inputs or { }));
  inputs = (builtins.getFlake %q).inputs;
in builtins.concatMap (n: all inputs.${n}) [%s ]`, flake, names.String())
}

// Prepare does what is safe before the approval of a change that the AI wrote:
// only downloads from the configured binary caches.
func (s *Session) Prepare(ctx context.Context, c *Checked, t *nix.Tracker) error {
	for paths := range slices.Chunk(c.Plan.Fetch, 500) {
		if _, err := s.logged(ctx, t, append([]string{"build", "--no-link"}, paths...)...); err != nil {
			return err
		}
	}
	return nil
}

var address = regexp.MustCompile(`(?:https?|ftp|git|ssh)://([A-Za-z0-9.-]+)`)

// directDownloads returns the hosts that building the derivations contacts.
// It fails if a download contains something from an encrypted file.
func (s *Session) directDownloads(drvs []string) ([]string, error) {
	var hosts []string
	for _, d := range drvs {
		data, err := os.ReadFile(d)
		if err != nil {
			return nil, err
		}
		text := string(data)
		if !strings.Contains(text, `("outputHash",`) {
			continue // builds without a fixed result have no network
		}
		for _, w := range s.secrets {
			if strings.Contains(text, w) {
				return nil, errors.New(lang.F("the download %s contains text from an encrypted file, which is not allowed", nix.Name(d)))
			}
		}
		found := address.FindAllStringSubmatch(text, -1)
		for _, m := range found {
			hosts = append(hosts, m[1])
		}
		if len(found) == 0 {
			hosts = append(hosts, filepath.Base(d))
		}
	}
	slices.Sort(hosts)
	return slices.Compact(hosts), nil
}
