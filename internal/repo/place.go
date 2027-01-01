package repo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/noa-nix/noa/internal/lang"
)

// Kind is how a configuration is kept.
type Kind int

// noa works with Ready. It can turn NoFlake and NoGit into that.
const (
	Ready   Kind = iota
	NoFlake      // configuration.nix, with channels
	NoGit        // a flake outside of Git
)

// Place is where a configuration is.
type Place struct {
	Dir   string // the folder of the flake, without links
	Kind  Kind
	InGit bool
}

// Look finds out how the configuration at path is kept. Like nixos-rebuild it
// follows links, of the folder and of flake.nix.
func Look(path string) (*Place, error) {
	dir, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, noConfig(path)
	} else if err != nil {
		return nil, err
	}
	for _, name := range []string{"flake.nix", "configuration.nix"} {
		file, err := filepath.EvalSymlinks(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		p := &Place{Dir: filepath.Dir(file)}
		_, gitErr := open(p.Dir)
		if gitErr != nil && !errors.Is(gitErr, git.ErrRepositoryNotExists) {
			return nil, gitErr
		}
		p.InGit = gitErr == nil
		switch {
		case name != "flake.nix":
			p.Kind = NoFlake
		case !p.InGit:
			p.Kind = NoGit
		}
		return p, nil
	}
	return nil, noConfig(path)
}

func noConfig(path string) error {
	return errors.New(lang.F("there is no NixOS configuration in %s. If yours is somewhere else, put its folder into ~/.config/noa/config.yaml: repo: <folder>", path))
}

func open(dir string) (*git.Repository, error) {
	return git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
}

// Lock is the path of flake.lock in the repository.
func (r *Repo) Lock() string { return filepath.Join(r.Sub, "flake.lock") }

// Flake is the address of the flake in a copy of the repository.
func (r *Repo) Flake(copied string) string {
	if r.Sub == "" {
		return "path:" + copied
	}
	return "path:" + copied + "?dir=" + r.Sub
}

const firstMessage = "The configuration before noa\n"

// Candidates lists what a new repository in dir would contain. Files that the
// user cannot read are left out: Nix would copy them to the store, where
// everybody can read them.
func Candidates(dir string) (files, private []string, err error) {
	const most = 50 << 20
	size := int64(0)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			return relErr
		}
		if err != nil {
			if d != nil && d.IsDir() && errors.Is(err, fs.ErrPermission) && rel != "." {
				private = append(private, rel+"/")
				return fs.SkipDir
			}
			return err
		}
		switch {
		case d.IsDir():
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil && rel != "." {
				return errors.New(lang.F("%s is a Git repository of its own, which noa does not support yet", rel))
			}
			return nil
		case d.Type()&os.ModeSymlink != 0:
			// Left behind by nix build
			if to, err := os.Readlink(p); err != nil || strings.HasPrefix(to, "/nix/store/") {
				return err
			}
		case !d.Type().IsRegular():
			return nil
		default:
			f, err := os.Open(p)
			if errors.Is(err, fs.ErrPermission) {
				private = append(private, rel)
				return nil
			} else if err != nil {
				return err
			}
			info, err := f.Stat()
			f.Close()
			if err != nil {
				return err
			}
			if info.Mode().Perm()&0o004 == 0 {
				private = append(private, rel)
				return nil
			}
			if size += info.Size(); size > most {
				return errors.New(lang.F("%s contains more than %d MB, which does not look like a configuration", dir, most>>20))
			}
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	attrs, err := attributes(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range files {
		if (&Repo{attrs: attrs}).Protected(f) {
			return nil, nil, errors.New(lang.F("%s belongs to files that Git should encrypt. noa would save it in plain text, so set up the Git repository yourself", f))
		}
	}
	return files, private, nil
}

// Init puts the files in dir under Git, as they are. Forget takes that back.
func (w Writer) Init(dir string, files []string) error {
	name, email, err := identity(nil)
	if err != nil {
		return err
	}
	_, err = w.do(&order{Do: "init", Root: dir, Files: files, Name: name, Email: email})
	return err
}

// Forget removes a repository in which nothing but Init has happened.
func (w Writer) Forget(dir string) error {
	_, err := w.do(&order{Do: "forget", Root: dir})
	return err
}

func initialize(dir string, files []string, author *object.Signature) (err error) {
	dot := filepath.Join(dir, ".git")
	if _, err := os.Lstat(dot); err == nil {
		return errors.New(lang.F("%s exists already", dot))
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dot))
		}
	}()
	g, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.Main}})
	if err != nil {
		return err
	}
	r := &Repo{Root: dir, git: g}
	idx, err := g.Storer.Index()
	if err != nil {
		return err
	}
	tree := plumbing.ZeroHash
	for _, f := range files {
		p := filepath.Join(dir, f)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		mode, data := filemode.Regular, []byte(nil)
		if info.Mode()&os.ModeSymlink != 0 {
			to, err := os.Readlink(p)
			if err != nil {
				return err
			}
			mode, data = filemode.Symlink, []byte(to)
		} else {
			if info.Mode()&0o100 != 0 {
				mode = filemode.Executable
			}
			if data, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		blob, err := r.store(plumbing.BlobObject, data)
		if err != nil {
			return err
		}
		if tree, err = r.replace(tree, strings.Split(f, "/"), blob, mode); err != nil {
			return err
		}
		setEntry(idx, Change{Path: f, After: append([]byte{}, data...)}, blob, mode)
	}
	hash, err := r.record(tree, nil, author, firstMessage)
	if err != nil {
		return err
	}
	if err := g.Storer.SetIndex(idx); err != nil {
		return err
	}
	return g.Storer.SetReference(plumbing.NewHashReference(plumbing.Main, hash))
}

func forget(dir string) error {
	r, err := Open(dir)
	if err != nil {
		return err
	}
	head, err := r.git.Head()
	if err != nil {
		return err
	}
	c, err := r.git.CommitObject(head.Hash())
	if err != nil {
		return err
	}
	if r.Root != dir || c.Message != firstMessage || c.NumParents() != 0 {
		return errors.New(lang.T("the repository is in use"))
	}
	return os.RemoveAll(filepath.Join(dir, ".git"))
}

// Tracks reports whether Git knows the file.
func (r *Repo) Tracks(path string) (bool, error) {
	files, err := r.Files()
	return slices.Contains(files, path), err
}
