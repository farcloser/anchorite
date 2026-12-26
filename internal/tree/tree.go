// Package tree is the files a run reads: their names, as git has them, and
// their contents.
package tree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// ErrGit is git failing on a directory that is a repository's.
var ErrGit = errors.New("git failed")

// ErrOutside is a path that is not in the tree.
var ErrOutside = errors.New("outside the tree")

// ErrNoContent is a name of the tree that is not a file with content of its
// own: a symbolic link, a submodule, an untracked repository.
var ErrNoContent = errors.New("not a file with content of its own")

// Tree is a set of named files. A name is a path from the tree's root, with
// forward slashes, as git writes it.
type Tree struct {
	// dir is the directory the tree was opened at, with no link in its path,
	// and prefix its name in the tree.
	dir    string
	root   string
	prefix string
	names  []string
	// unread is the directories that could not be opened.
	unread []error
}

// Open returns the tree that dir is in: the checkout of dir's repository, the
// files git tracks and the untracked ones it does not ignore, or, when dir is
// in no repository, dir itself with every file under it.
func Open(ctx context.Context, dir string) (*Tree, error) {
	dir, err := physical(dir)
	if err != nil {
		return nil, fmt.Errorf("naming the directory: %w", err)
	}

	if !inRepository(dir) {
		names, unread, walked := walk(dir)
		if walked != nil {
			return nil, walked
		}

		return &Tree{dir: dir, root: dir, names: names, unread: unread}, nil
	}

	where, err := git(ctx, dir, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return nil, err
	}

	root, prefix, _ := strings.Cut(strings.TrimSuffix(string(where), "\n"), "\n")

	// Each name comes after a letter and a space. A file git tracks and the
	// disk no longer has is in the index until the deletion is staged, and is
	// listed a second time as removed; one git is told to skip, by a sparse
	// checkout or by hand, is listed as skipped. git also calls removed a
	// file it could not look at: only the disk says that a file is not in the
	// checkout.
	listed, err := git(ctx, root, "ls-files", "-z", "-t", "--cached", "--others", "--exclude-standard", "--deleted")
	if err != nil {
		return nil, err
	}

	const (
		removed = "R"
		skipped = "S"
	)

	gone := map[string]bool{}
	names := []string{}

	for entry := range strings.SplitSeq(string(listed), "\x00") {
		state, name, _ := strings.Cut(entry, " ")
		// git names an untracked repository as a directory, with its slash.
		name = strings.TrimSuffix(name, "/")

		switch {
		case name == "":
		case (state == removed || state == skipped) && absent(root, name):
			gone[name] = true
		default:
			names = append(names, name)
		}
	}

	names = slices.DeleteFunc(names, func(name string) bool { return gone[name] })

	slices.Sort(names)

	return &Tree{
		dir:    dir,
		root:   filepath.FromSlash(root),
		prefix: prefix,
		names:  slices.Compact(names),
	}, nil
}

// Unread returns an error for each directory of the tree that could not be
// opened: the files under it are not among the names.
func (t *Tree) Unread() []error {
	return t.unread
}

// Names returns the name of every file of the tree, sorted. A submodule and an
// untracked repository are one name each.
func (t *Tree) Names() []string {
	return t.names
}

// Name returns the name in the tree of a path given from the directory the
// tree was opened at, or as an absolute path. The tree's root is ".".
func (t *Tree) Name(given string) (string, error) {
	relative := given

	if filepath.IsAbs(given) {
		var err error

		// Two paths to one file compare only once neither goes through a link.
		// The file itself may be a link, and is named, not followed.
		if parent, linked := physical(filepath.Dir(given)); linked == nil {
			given = filepath.Join(parent, filepath.Base(given))
		}

		relative, err = filepath.Rel(t.dir, given)
		if err != nil {
			return "", fmt.Errorf("%s: %w", given, ErrOutside)
		}
	}

	name := path.Join(t.prefix, filepath.ToSlash(relative))
	if name == ".." || strings.HasPrefix(name, "../") {
		return "", fmt.Errorf("%s: %w", given, ErrOutside)
	}

	return name, nil
}

// Read returns the content of a named file, or ErrNoContent for a name that
// has none of its own.
func (t *Tree) Read(name string) ([]byte, error) {
	onDisk := filepath.Join(t.root, filepath.FromSlash(name))

	info, err := os.Lstat(onDisk)
	if err != nil {
		return nil, fmt.Errorf("reading a file of the tree: %w", err)
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", name, ErrNoContent)
	}

	content, err := os.ReadFile(onDisk) // #nosec G304 -- the name is one of the tree's own.
	if err != nil {
		return nil, fmt.Errorf("reading a file of the tree: %w", err)
	}

	return content, nil
}

// absent says whether the disk has no file under a name of the checkout.
func absent(root, name string) bool {
	_, err := os.Lstat(filepath.Join(filepath.FromSlash(root), filepath.FromSlash(name)))

	// A name under what is now a file is not there either.
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func physical(dir string) (string, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", err //nolint:wrapcheck // The caller names what it was doing.
	}

	return filepath.EvalSymlinks(absolute) //nolint:wrapcheck // As above.
}

// inRepository tells whether dir or a directory above it holds a .git, which
// is a directory in a clone and a file in a worktree or a submodule.
func inRepository(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}

		dir = parent
	}
}

func git(ctx context.Context, dir, subcommand string, arguments ...string) ([]byte, error) {
	// #nosec G204 -- the arguments are this package's own.
	command := exec.CommandContext(ctx, "git", append([]string{"-C", dir, subcommand}, arguments...)...)

	var said bytes.Buffer

	command.Stderr = &said

	out, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf(
			"git %s: %w: %s: %w", subcommand, err, strings.TrimSpace(said.String()), ErrGit,
		)
	}

	return out, nil
}

// walk returns the names of the files under root, and an error for each
// directory under it that could not be opened.
func walk(root string) (names []string, unread []error, err error) {
	names = []string{}

	err = filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			unread = append(unread, fmt.Errorf("reading a directory of the tree: %w", err))

			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		if entry.IsDir() {
			return nil
		}

		relative, err := filepath.Rel(root, file)
		if err != nil {
			return fmt.Errorf("naming a file of the directory: %w", err)
		}

		names = append(names, filepath.ToSlash(relative))

		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("walking the directory: %w", err)
	}

	slices.Sort(names)

	return names, unread, nil
}
