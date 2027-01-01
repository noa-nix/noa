// Package repo reads the configuration repository, works on a private copy of
// it, and commits exactly the files noa changed.
//
// go-git does not run clean/smudge filters. Adding a git-crypt file with it
// would commit the plaintext, so files with a filter are never written here.
package repo

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/gitattributes"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"

	"github.com/noa-nix/noa/internal/lang"
)

// Repo is the user's configuration repository.
type Repo struct {
	Root  string // the top folder
	Sub   string // the folder of the flake below that, or empty
	git   *git.Repository
	attrs gitattributes.Matcher
}

// Open opens the repository that contains dir, the folder of the flake.
func Open(dir string) (*Repo, error) {
	g, err := open(dir)
	if err != nil {
		return nil, fmt.Errorf(lang.T("%s is not a Git repository: %w"), dir, err)
	}
	tree, err := g.Worktree()
	if err != nil {
		return nil, err
	}
	root := tree.Filesystem.Root()
	sub, err := filepath.Rel(root, dir)
	if err != nil {
		return nil, err
	}
	if sub == "." {
		sub = ""
	}
	attrs, err := attributes(root)
	if err != nil {
		return nil, err
	}
	return &Repo{Root: root, Sub: sub, git: g, attrs: attrs}, nil
}

func attributes(root string) (gitattributes.Matcher, error) {
	patterns, err := gitattributes.ReadPatterns(osfs.New(root), nil)
	if err != nil {
		return nil, fmt.Errorf(lang.T("reading .gitattributes: %w"), err)
	}
	return gitattributes.NewMatcher(patterns), nil
}

// Protected reports whether Git stores the file differently from what is on
// disk, as git-crypt does. noa neither shows nor changes such files.
func (r *Repo) Protected(path string) bool {
	m, ok := r.attrs.Match(strings.Split(path, "/"), []string{"filter"})
	return ok && m["filter"] != nil && !m["filter"].IsUnset() && !m["filter"].IsUnspecified()
}

// Head is the current commit.
func (r *Repo) Head() (string, error) {
	h, err := r.git.Head()
	if err != nil {
		return "", err
	}
	return h.Hash().String(), nil
}

// State lists the files with changes that are not committed, and counts the
// commits that the remote branch does not have. It cannot tell whether an
// encrypted file on disk was changed.
func (r *Repo) State() (changed []string, ahead int, err error) {
	ref, err := r.git.Head()
	if err != nil {
		return nil, 0, err
	}
	head, err := r.git.CommitObject(ref.Hash())
	if err != nil {
		return nil, 0, err
	}
	files, err := head.Files()
	if err != nil {
		return nil, 0, err
	}
	committed := map[string]plumbing.Hash{}
	if err := files.ForEach(func(f *object.File) error { committed[f.Name] = f.Hash; return nil }); err != nil {
		return nil, 0, err
	}
	idx, err := r.git.Storer.Index()
	if err != nil {
		return nil, 0, err
	}
	for _, e := range idx.Entries {
		if e.Mode == filemode.Submodule {
			continue
		}
		same := committed[e.Name] == e.Hash
		delete(committed, e.Name)
		if same && !r.Protected(e.Name) {
			p := filepath.Join(r.Root, e.Name)
			var data []byte
			if e.Mode == filemode.Symlink {
				var target string
				target, err = os.Readlink(p)
				data = []byte(target)
			} else {
				data, err = os.ReadFile(p)
			}
			same = err == nil && plumbing.ComputeHash(plumbing.BlobObject, data) == e.Hash
		}
		if !same {
			changed = append(changed, e.Name)
		}
	}
	for f := range committed {
		changed = append(changed, f) // deleted
	}

	name, err := r.upstream(ref.Name())
	if err != nil || name == "" {
		return changed, 0, err
	}
	there, err := r.git.Reference(name, true)
	if err != nil {
		return changed, 0, nil // never pushed or fetched
	}
	pushed := map[plumbing.Hash]bool{}
	log, err := r.git.Log(&git.LogOptions{From: there.Hash()})
	if err != nil {
		return nil, 0, err
	}
	if err := log.ForEach(func(c *object.Commit) error { pushed[c.Hash] = true; return nil }); err != nil {
		return nil, 0, err
	}
	log, err = r.git.Log(&git.LogOptions{From: ref.Hash()})
	if err != nil {
		return nil, 0, err
	}
	err = log.ForEach(func(c *object.Commit) error {
		if !pushed[c.Hash] {
			ahead++
		}
		return nil
	})
	return changed, ahead, err
}

// upstream returns what Git knows of the remote branch, or nothing if the
// branch has none.
func (r *Repo) upstream(branch plumbing.ReferenceName) (plumbing.ReferenceName, error) {
	cfg, err := r.git.Config()
	if err != nil {
		return "", err
	}
	b := cfg.Branches[branch.Short()]
	if b == nil || b.Remote == "" {
		return "", nil
	}
	return plumbing.NewRemoteReferenceName(b.Remote, b.Merge.Short()), nil
}

// Files lists the tracked files, relative to the root.
func (r *Repo) Files() ([]string, error) {
	idx, err := r.git.Storer.Index()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range idx.Entries {
		if e.Mode == filemode.Submodule {
			return nil, errors.New(lang.F("%s is a Git submodule, which noa does not support yet", e.Name))
		}
		out = append(out, e.Name)
	}
	return out, nil
}

// Copy is a private working copy with the state it was taken from.
type Copy struct {
	Dir  string
	repo *Repo
	head plumbing.Hash
	sums map[string][32]byte
}

// Copy puts all tracked files, with uncommitted edits, into dir.
func (r *Repo) Copy(dir string) (*Copy, error) {
	files, err := r.Files()
	if err != nil {
		return nil, err
	}
	head, err := r.git.Head()
	if err != nil {
		return nil, fmt.Errorf(lang.T("the repository has no commit yet: %w"), err)
	}
	c := &Copy{Dir: dir, repo: r, head: head.Hash(), sums: map[string][32]byte{}}
	for _, f := range files {
		src, dst := filepath.Join(r.Root, f), filepath.Join(dir, f)
		info, err := os.Lstat(src)
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted but not committed yet
		} else if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(src)
			if err != nil {
				return nil, err
			}
			if err := os.Symlink(target, dst); err != nil {
				return nil, err
			}
			c.sums[f] = sha256.Sum256([]byte(target))
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, data, info.Mode().Perm()|0o600); err != nil {
			return nil, err
		}
		c.sums[f] = sha256.Sum256(data)
	}
	return c, nil
}

// Change is one file that differs between the copy and its origin. A nil
// After means the file was deleted.
type Change struct {
	Path          string
	Before, After []byte
}

// Changes lists what was changed in the copy, sorted by path.
func (c *Copy) Changes() ([]Change, error) {
	var out []Change
	seen := map[string]bool{}
	err := filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(c.Dir, p)
		if err != nil {
			return err
		}
		seen[rel] = true
		after, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum, known := c.sums[rel]
		if known && sum == sha256.Sum256(after) {
			return nil
		}
		var before []byte
		if known {
			if before, err = os.ReadFile(filepath.Join(c.repo.Root, rel)); err != nil {
				return err
			}
		}
		out = append(out, Change{rel, before, after})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for f := range c.sums {
		if _, err := os.Lstat(filepath.Join(c.Dir, f)); seen[f] || err == nil {
			continue
		}
		before, err := os.ReadFile(filepath.Join(c.repo.Root, f))
		if err != nil {
			return nil, err
		}
		out = append(out, Change{Path: f, Before: before})
	}
	slices.SortFunc(out, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// Uncommitted means that a file has changes of the user that are not in Git. A
// commit of noa would swallow them.
type Uncommitted struct{ Root, Path string }

func (u *Uncommitted) Error() string {
	name, in := quoted(u.Path), "git -C "+quoted(u.Root)+" "
	return lang.F(`%s has changes that are not committed in Git, and noa would have to change the same file. It leaves the file alone, so that your changes and those of noa do not get mixed up.

To see your changes:
   %s
To keep them, commit them and repeat your request:
   %s
   %s`, u.Path, in+"diff HEAD -- "+name, in+"add -- "+name, in+`commit -m "Describe your change" -- `+name)
}

// quoted writes a path for the shell, plainly if possible.
func quoted(path string) string {
	if !regexp.MustCompile(`[^\w@%+=:,./-]`).MatchString(path) {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// committed makes sure that the content with this sum is the one in Git.
func (r *Repo) committed(parent *object.Commit, path string, sum [32]byte, exists bool) error {
	f, err := parent.File(path)
	if errors.Is(err, object.ErrFileNotFound) {
		if exists {
			return &Uncommitted{r.Root, path}
		}
		return nil
	}
	if err != nil {
		return err
	}
	s, err := f.Contents()
	if err != nil {
		return err
	}
	if !exists || sha256.Sum256([]byte(s)) != sum {
		return &Uncommitted{r.Root, path}
	}
	return nil
}

// Committed returns an Uncommitted error if noa could not save a change of one
// of these files.
func (c *Copy) Committed(paths ...string) error {
	parent, err := c.repo.git.CommitObject(c.head)
	if err != nil {
		return err
	}
	for _, p := range paths {
		sum, exists := c.sums[p]
		if err := c.repo.committed(parent, p, sum, exists); err != nil {
			return err
		}
	}
	return nil
}

// ErrMoved means the repository changed after it was copied.
var ErrMoved = errors.New("your configuration changed in the meantime")

func (c *Copy) unchanged() error {
	head, err := c.repo.git.Head()
	if err != nil {
		return err
	}
	if head.Hash() != c.head {
		return ErrMoved
	}
	files, err := c.repo.Files()
	if err != nil {
		return err
	}
	present := 0
	for _, f := range files {
		p := filepath.Join(c.repo.Root, f)
		var data []byte
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			data = []byte(target)
		} else if data, err = os.ReadFile(p); err != nil {
			return err
		}
		if c.sums[f] != sha256.Sum256(data) {
			return ErrMoved
		}
		present++
	}
	if present != len(c.sums) {
		return ErrMoved
	}
	return nil
}

// Commit is a commit made by noa that can still be taken back.
type Commit struct {
	ID string
	saved
	repo   *Repo
	writer Writer
}

// Commit writes the changes to the repository and commits them alone. Other
// uncommitted or staged work of the user stays as it is.
func (c *Copy) Commit(w Writer, changes []Change, message string) (*Commit, error) {
	name, email, err := identity(c.repo.git)
	if err != nil {
		return nil, err
	}
	done, err := w.do(&order{Do: "commit", Root: c.repo.Root, Name: name, Email: email, Message: message,
		Head: c.head, Sums: c.sums, Changes: changes})
	if err != nil {
		return nil, err
	}
	return &Commit{ID: done.Hash.String()[:7], saved: *done, repo: c.repo, writer: w}, nil
}

func (c *Copy) commit(changes []Change, message string, author *object.Signature) (*saved, error) {
	r := c.repo
	if _, err := os.Stat(filepath.Join(r.Root, ".git", "index.lock")); err == nil {
		return nil, errors.New(lang.T("another Git command is running in the repository"))
	}
	if err := c.unchanged(); err != nil {
		return nil, err
	}
	head, err := r.git.Head()
	if err != nil {
		return nil, err
	}
	if !head.Name().IsBranch() {
		return nil, errors.New(lang.T("the repository is not on a branch"))
	}
	parent, err := r.git.CommitObject(head.Hash())
	if err != nil {
		return nil, err
	}
	for _, ch := range changes {
		if r.Protected(ch.Path) {
			return nil, errors.New(lang.F("%s is encrypted in Git, noa does not change it", ch.Path))
		}
		if err := r.committed(parent, ch.Path, sha256.Sum256(ch.Before), ch.Before != nil); err != nil {
			return nil, err
		}
	}

	idx, err := r.git.Storer.Index()
	if err != nil {
		return nil, err
	}
	old := *idx
	old.Entries = slices.Clone(idx.Entries)
	res := &saved{Parent: head.Hash(), Branch: head.Name(), Changes: changes, OldIndex: &old}

	tree := parent.TreeHash
	for _, ch := range changes {
		var blob plumbing.Hash
		mode := filemode.Regular
		if ch.After != nil {
			if blob, err = r.store(plumbing.BlobObject, ch.After); err != nil {
				return nil, err
			}
			if f, err := parent.File(ch.Path); err == nil {
				mode = f.Mode
			}
		}
		if tree, err = r.replace(tree, strings.Split(ch.Path, "/"), blob, mode); err != nil {
			return nil, err
		}
		setEntry(idx, ch, blob, mode)
	}
	if res.Hash, err = r.record(tree, []plumbing.Hash{head.Hash()}, author, message); err != nil {
		return nil, err
	}

	if err := r.write(changes, false); err != nil {
		return nil, errors.Join(err, r.write(changes, true))
	}
	if err := r.git.Storer.SetIndex(idx); err != nil {
		return nil, errors.Join(err, r.write(changes, true))
	}
	ref := plumbing.NewHashReference(head.Name(), res.Hash)
	if err := r.git.Storer.CheckAndSetReference(ref, head); err != nil {
		return nil, errors.Join(err, r.restore(res))
	}
	return res, nil
}

// record stores a commit without making it the current one.
func (r *Repo) record(tree plumbing.Hash, parents []plumbing.Hash, author *object.Signature, message string) (plumbing.Hash, error) {
	c := &object.Commit{Author: *author, Committer: *author, Message: message, TreeHash: tree, ParentHashes: parents}
	obj := r.git.Storer.NewEncodedObject()
	if err := c.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return r.keep(obj)
}

// Revert returns the changes that take back the commits, given newest first.
// It fails if something changed in the same files since.
func (r *Repo) Revert(hashes []string) ([]Change, error) {
	ref, err := r.git.Head()
	if err != nil {
		return nil, err
	}
	head, err := r.git.CommitObject(ref.Hash())
	if err != nil {
		return nil, err
	}
	content := func(c *object.Commit, path string) ([]byte, error) {
		f, err := c.File(path)
		if errors.Is(err, object.ErrFileNotFound) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		s, err := f.Contents()
		return []byte(s), err
	}
	same := func(a, b []byte) bool { return (a == nil) == (b == nil) && bytes.Equal(a, b) }
	now := map[string][]byte{}
	for _, h := range hashes {
		c, err := r.git.CommitObject(plumbing.NewHash(h))
		if err != nil {
			return nil, errors.New(lang.F("commit %.7s is gone", h))
		}
		if in, err := c.IsAncestor(head); err != nil || !in {
			return nil, errors.New(lang.F("commit %.7s is not part of the current branch", h))
		}
		if c.NumParents() != 1 {
			return nil, errors.New(lang.F("commit %.7s has no single predecessor", h))
		}
		parent, err := c.Parent(0)
		if err != nil {
			return nil, err
		}
		before, err := parent.Tree()
		if err != nil {
			return nil, err
		}
		after, err := c.Tree()
		if err != nil {
			return nil, err
		}
		diff, err := before.Diff(after)
		if err != nil {
			return nil, err
		}
		paths := map[string]bool{}
		for _, d := range diff {
			for _, p := range []string{d.From.Name, d.To.Name} {
				if p != "" {
					paths[p] = true
				}
			}
		}
		for p := range paths {
			if r.Protected(p) {
				return nil, errors.New(lang.F("%s is encrypted", p))
			}
			if _, ok := now[p]; !ok {
				if now[p], err = content(head, p); err != nil {
					return nil, err
				}
			}
			then, err := content(c, p)
			if err != nil {
				return nil, err
			}
			if !same(now[p], then) {
				return nil, errors.New(lang.F("%s was changed again since", p))
			}
			if now[p], err = content(parent, p); err != nil {
				return nil, err
			}
		}
	}
	var out []Change
	for _, p := range slices.Sorted(maps.Keys(now)) {
		before, err := content(head, p)
		if err != nil {
			return nil, err
		}
		if !same(before, now[p]) {
			out = append(out, Change{p, before, now[p]})
		}
	}
	return out, nil
}

// Undo takes the commit back, unless the user has moved on since.
func (c *Commit) Undo() error {
	_, err := c.writer.do(&order{Do: "undo", Root: c.repo.Root, Undo: &c.saved})
	return err
}

func (r *Repo) undo(c *saved) error {
	ref := plumbing.NewHashReference(c.Branch, c.Parent)
	if err := r.git.Storer.CheckAndSetReference(ref, plumbing.NewHashReference(c.Branch, c.Hash)); err != nil {
		return err
	}
	return r.restore(c)
}

func (r *Repo) restore(c *saved) error {
	return errors.Join(r.git.Storer.SetIndex(c.OldIndex), r.write(c.Changes, true))
}

func (r *Repo) write(changes []Change, back bool) error {
	for _, ch := range changes {
		data := ch.After
		if back {
			data = ch.Before
		}
		p := filepath.Join(r.Root, ch.Path)
		if data == nil {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// keep stores an object. go-git lets only its owner read it, so that nobody
// else could use the repository. Like Git, this gives it the usual permissions.
func (r *Repo) keep(obj plumbing.EncodedObject) (plumbing.Hash, error) {
	hash, err := r.git.Storer.SetEncodedObject(obj)
	if err != nil {
		return hash, err
	}
	s, ok := r.git.Storer.(*filesystem.Storage)
	if !ok {
		return hash, nil
	}
	dir, name := s.Filesystem().Root(), hash.String()
	info, err := os.Stat(filepath.Join(dir, "HEAD"))
	if err != nil {
		return hash, err
	}
	err = os.Chmod(filepath.Join(dir, "objects", name[:2], name[2:]), info.Mode().Perm()&0o444)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil // it was there already, in a pack
	}
	return hash, err
}

func (r *Repo) store(t plumbing.ObjectType, data []byte) (plumbing.Hash, error) {
	obj := r.git.Storer.NewEncodedObject()
	obj.SetType(t)
	w, err := obj.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := w.Write(data); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := w.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return r.keep(obj)
}

// replace returns the tree with one file set to blob, or removed if blob is zero.
func (r *Repo) replace(tree plumbing.Hash, path []string, blob plumbing.Hash, mode filemode.FileMode) (plumbing.Hash, error) {
	t := &object.Tree{}
	if tree != plumbing.ZeroHash {
		var err error
		if t, err = r.git.TreeObject(tree); err != nil {
			return plumbing.ZeroHash, err
		}
	}
	entries := slices.Clone(t.Entries)
	i := slices.IndexFunc(entries, func(e object.TreeEntry) bool { return e.Name == path[0] })
	entry := object.TreeEntry{Name: path[0], Mode: mode, Hash: blob}
	if len(path) > 1 {
		var sub plumbing.Hash
		if i >= 0 && entries[i].Mode == filemode.Dir {
			sub = entries[i].Hash
		}
		h, err := r.replace(sub, path[1:], blob, mode)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		entry = object.TreeEntry{Name: path[0], Mode: filemode.Dir, Hash: h}
	}
	switch {
	case entry.Hash == plumbing.ZeroHash && i >= 0:
		entries = slices.Delete(entries, i, i+1)
	case entry.Hash == plumbing.ZeroHash:
	case i >= 0:
		entries[i] = entry
	default:
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return plumbing.ZeroHash, nil
	}
	key := func(e object.TreeEntry) string { // Git sorts directories as "name/"
		if e.Mode == filemode.Dir {
			return e.Name + "/"
		}
		return e.Name
	}
	slices.SortFunc(entries, func(a, b object.TreeEntry) int { return strings.Compare(key(a), key(b)) })
	obj := r.git.Storer.NewEncodedObject()
	if err := (&object.Tree{Entries: entries}).Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return r.keep(obj)
}

func setEntry(idx *index.Index, ch Change, blob plumbing.Hash, mode filemode.FileMode) {
	idx.Entries = slices.DeleteFunc(idx.Entries, func(e *index.Entry) bool { return e.Name == ch.Path })
	if ch.After != nil {
		// A zero timestamp makes Git compare the content once
		idx.Entries = append(idx.Entries, &index.Entry{Name: ch.Path, Hash: blob, Mode: mode, Size: uint32(len(ch.After))})
	}
	slices.SortFunc(idx.Entries, func(a, b *index.Entry) int { return strings.Compare(a.Name, b.Name) })
}
