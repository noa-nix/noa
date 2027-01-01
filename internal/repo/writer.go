package repo

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"golang.org/x/sys/unix"

	"github.com/noa-nix/noa/internal/lang"
)

// Writer changes a repository, which may belong to root. noa itself never runs
// as root: it then starts a second noa that carries out one order.
type Writer struct {
	// AsRoot hands an order to Execute, running as root, and returns its answer.
	AsRoot func(order []byte) ([]byte, error)
}

type order struct {
	Do          string // init, forget, commit, undo or pushed
	Root        string
	Name, Email string              `json:",omitempty"`
	Files       []string            `json:",omitempty"`
	Message     string              `json:",omitempty"`
	Head        plumbing.Hash       // what the changes are based on
	Sums        map[string][32]byte `json:",omitempty"`
	Changes     []Change            `json:",omitempty"`
	Undo        *saved              `json:",omitempty"`
}

// saved is what it takes to undo a commit.
type saved struct {
	Hash, Parent plumbing.Hash
	Branch       plumbing.ReferenceName
	Changes      []Change
	OldIndex     *index.Index
}

func writable(dir string) bool {
	for _, p := range []string{dir, filepath.Join(dir, ".git")} {
		if err := unix.Access(p, unix.W_OK); err != nil && !errors.Is(err, unix.ENOENT) {
			return false
		}
	}
	return true
}

func rootOwns(dir string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}

// NeedsRoot reports whether only root may change the folder. It fails if noa
// cannot change it at all.
func NeedsRoot(dir string) (bool, error) {
	if writable(dir) {
		return false, nil
	}
	if !rootOwns(dir) {
		return false, errors.New(lang.F("you may not change %s, which belongs to another user", dir))
	}
	return true, nil
}

func (w Writer) do(o *order) (*saved, error) {
	root, err := NeedsRoot(o.Root)
	if err != nil {
		return nil, err
	}
	if !root {
		return o.carryOut()
	}
	if w.AsRoot == nil {
		return nil, errors.New(lang.F("only root may change %s", o.Root))
	}
	data, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	out, err := w.AsRoot(data)
	if err != nil {
		if strings.Contains(err.Error(), ErrMoved.Error()) { // only the text comes back
			return nil, ErrMoved
		}
		return nil, err
	}
	var res *saved
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf(lang.T("unclear answer while saving: %w"), err)
	}
	return res, nil
}

// Execute carries out an order as root. It only touches a folder that belongs
// to root, never one of another user.
func Execute(data []byte) ([]byte, error) {
	var o order
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(o.Root) || !rootOwns(o.Root) {
		return nil, errors.New(lang.F("%s does not belong to root", o.Root))
	}
	syscall.Umask(0o022)
	res, err := o.carryOut()
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

func (o *order) carryOut() (*saved, error) {
	changes := o.Changes
	if o.Undo != nil {
		changes = append(changes, o.Undo.Changes...)
	}
	for _, ch := range changes {
		if err := inside(o.Root, ch.Path); err != nil {
			return nil, err
		}
	}
	for _, f := range o.Files {
		if err := inside(o.Root, filepath.Dir(f)); err != nil {
			return nil, err
		}
	}
	author := &object.Signature{Name: o.Name, Email: o.Email, When: time.Now()}
	switch o.Do {
	case "init":
		return nil, initialize(o.Root, o.Files, author)
	case "forget":
		return nil, forget(o.Root)
	}
	r, err := Open(o.Root)
	if err != nil {
		return nil, err
	}
	switch {
	case o.Do == "commit":
		c := &Copy{repo: r, head: o.Head, sums: o.Sums}
		return c.commit(o.Changes, o.Message, author)
	case o.Do == "undo" && o.Undo != nil:
		return nil, r.undo(o.Undo)
	case o.Do == "pushed":
		return nil, r.pushed(o.Head)
	}
	return nil, errors.New("unknown order " + o.Do)
}

// Pushed notes in a repository of root that the current commit was pushed. Git
// runs as the user then and cannot do it. Elsewhere it already has.
func (w Writer) Pushed(r *Repo) error {
	if root, err := NeedsRoot(r.Root); err != nil || !root {
		return err
	}
	ref, err := r.git.Head()
	if err != nil {
		return err
	}
	_, err = w.do(&order{Do: "pushed", Root: r.Root, Head: ref.Hash()})
	return err
}

func (r *Repo) pushed(head plumbing.Hash) error {
	ref, err := r.git.Head()
	if err != nil {
		return err
	}
	there, err := r.upstream(ref.Name())
	if err != nil || there == "" {
		return err
	}
	return r.git.Storer.SetReference(plumbing.NewHashReference(there, head))
}

// inside makes sure that a path does not lead out of root, not by a link either.
func inside(root, path string) error {
	if !filepath.IsLocal(path) || path == ".git" || strings.HasPrefix(path, ".git/") {
		return errors.New(lang.F("%s is not part of the configuration", path))
	}
	p := root
	for part := range strings.SplitSeq(path, "/") {
		p = filepath.Join(p, part)
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New(lang.F("%s is a link", path))
		}
	}
	return nil
}

// identity returns whom a commit is by. Without settings it is made up of the
// user and the computer, like Git does it.
func identity(g *git.Repository) (name, email string, err error) {
	var cfg *config.Config
	if g != nil {
		cfg, err = g.ConfigScoped(config.GlobalScope)
	} else {
		cfg, err = config.LoadConfig(config.GlobalScope)
	}
	if err != nil {
		return "", "", err
	}
	name, email = cfg.User.Name, cfg.User.Email
	if name != "" && email != "" {
		return name, email, nil
	}
	u, err := user.Current()
	if err != nil {
		return "", "", err
	}
	host, err := os.Hostname()
	if err != nil {
		return "", "", err
	}
	if name == "" {
		if name, _, _ = strings.Cut(u.Name, ","); name == "" {
			name = u.Username
		}
	}
	if email == "" {
		email = u.Username + "@" + host
	}
	return name, email, nil
}
