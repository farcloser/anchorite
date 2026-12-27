// Package tree is the files a run reads: their names, as git has them, and
// their contents.
package tree

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// ErrGit is git failing on a directory that is a repository's.
var ErrGit = errors.New("git failed")

// ErrNoCommit is a name that is no commit of the repository.
var ErrNoCommit = errors.New("no such commit")

// ErrNoRepository is a directory that is in no repository, asked for a commit.
var ErrNoRepository = errors.New("in no repository")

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
	// dirs is the directories of a tree that is no repository. One that
	// holds no file is a name there, and git has none.
	dirs []string
	// unread is the directories that could not be opened.
	unread []error
	// held is every name and every directory above one, and folded is each of
	// them by its lower case: of two that differ by case, the last in git's
	// order.
	held   map[string]bool
	folded map[string]string
	// commit is the short id of the commit the tree is of, objects the
	// object of each of its files that has content of its own. A checkout
	// has neither.
	commit  string
	objects map[string]string
}

// Found is what a tree has under a name.
type Found struct {
	// There says that a file or a directory of the tree has the name.
	There bool
	// Cased is the name the tree has that differs only by case, when it has
	// one and not the name itself.
	Cased string
	// Repository is the name the path runs into that is a repository of its
	// own, a submodule or one git does not track: the tree has none of its
	// files.
	Repository string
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
		walked := &Tree{dir: dir, root: dir}

		err = walked.walk()
		if err != nil {
			return nil, err
		}

		return planted(walked), nil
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

	return planted(&Tree{
		dir:    dir,
		root:   filepath.FromSlash(root),
		prefix: prefix,
		names:  slices.Compact(names),
	}), nil
}

// At returns the tree of a commit of the repository dir is in: the files of
// that commit, which Read reads from git. Nothing is checked out.
func At(ctx context.Context, dir, commit string) (*Tree, error) {
	dir, err := physical(dir)
	if err != nil {
		return nil, fmt.Errorf("naming the directory: %w", err)
	}

	if !inRepository(dir) {
		return nil, fmt.Errorf("%s: %w", dir, ErrNoRepository)
	}

	// A name that starts with a dash is still a name. It is resolved alone:
	// what is written after one that ends in a pattern, `:/text`, joins the
	// pattern.
	named, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", commit)
	if err != nil {
		return nil, unnamed(ctx, commit, err)
	}

	object := strings.TrimSpace(string(named))

	// git gives a name that excludes, `^old`, back with its mark: only an
	// object goes on.
	if strings.Trim(object, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("%s: %w", commit, ErrNoCommit)
	}

	// A tag is of what it names, and an object the repository does not hold
	// is none.
	named, err = git(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", object+"^{}")
	if err != nil {
		return nil, unnamed(ctx, commit, err)
	}

	whole := strings.TrimSpace(string(named))

	// One that names a tree or a file is no commit. git is asked what the
	// object is: asked for a commit, it says of a tree what it says of an
	// object it cannot read.
	kind, err := git(ctx, dir, "cat-file", "-t", whole)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(string(kind)) != "commit" {
		return nil, fmt.Errorf("%s: %w", commit, ErrNoCommit)
	}

	about, err := git(ctx, dir, "rev-parse", "--show-toplevel", "--short", whole)
	if err != nil {
		return nil, err
	}

	root, short, _ := strings.Cut(strings.TrimSuffix(string(about), "\n"), "\n")

	listed, err := git(ctx, root, "ls-tree", "-r", "-z", whole)
	if err != nil {
		return nil, err
	}

	// A commit is read whole, whatever directory of it the run started in:
	// its tree is opened at its root.
	files := &Tree{
		dir: filepath.FromSlash(root), root: filepath.FromSlash(root), commit: short,
		objects: map[string]string{},
	}

	for entry := range strings.SplitSeq(string(listed), "\x00") {
		// An entry is a mode, a type and an object, then a tab and the name.
		about, name, entire := strings.Cut(entry, "\t")
		if !entire {
			continue
		}

		files.names = append(files.names, name)

		// A symbolic link's content is the path it points at, and a
		// submodule's is not in this repository.
		if fields := strings.Fields(about); len(fields) == entryFields && strings.HasPrefix(fields[0], regular) {
			files.objects[name] = fields[2]
		}
	}

	slices.Sort(files.names)

	return planted(files), nil
}

// unnamed is the error of a name git did not resolve. Asked to verify a name
// quietly, git says nothing of one that is none, and ends in failure, with a
// status that is not always the same. A git that said something failed. So
// did one that did not end by itself: stopped by a signal, or with the run,
// when on Windows it ends as one that found no name does.
func unnamed(ctx context.Context, commit string, err error) error {
	var (
		failed *gitError
		ended  *exec.ExitError
	)

	if ctx.Err() == nil && errors.As(err, &failed) && failed.said == "" &&
		errors.As(failed.ended, &ended) && ended.Exited() {
		return fmt.Errorf("%s: %w", commit, ErrNoCommit)
	}

	return err
}

// gitError is git ending in failure: how it ended, and what it said.
type gitError struct {
	subcommand string
	ended      error
	said       string
}

func (e *gitError) Error() string {
	// A git that was stopped says nothing.
	if e.said == "" {
		return fmt.Sprintf("git %s: %v: %v", e.subcommand, e.ended, ErrGit)
	}

	return fmt.Sprintf("git %s: %v: %s: %v", e.subcommand, e.ended, e.said, ErrGit)
}

func (e *gitError) Unwrap() []error {
	return []error{e.ended, ErrGit}
}

const (
	// entryFields is the fields `git ls-tree` writes before a name, and
	// `git cat-file --batch` before an object; regular is what the mode of a
	// file with content of its own starts with.
	entryFields = 3
	regular     = "100"
)

// Commit returns the short id of the commit the tree is of, and nothing for
// a checkout.
func (t *Tree) Commit() string {
	return t.commit
}

// File is a file of a tree, with its content.
type File struct {
	Name    string
	Content []byte
}

// Read gives each named file in turn, in the order named, with its content
// or with what kept it from being read: ErrNoContent for a name that has no
// content of its own. A checkout's files are read from disk and a commit's
// from git, one held at a time. When git fails, its error comes with no
// file, and nothing comes after it.
func (t *Tree) Read(ctx context.Context, names []string) iter.Seq2[File, error] {
	if t.commit != "" {
		return func(yield func(File, error) bool) { t.stored(ctx, names, yield) }
	}

	return func(yield func(File, error) bool) {
		for _, name := range names {
			content, err := t.onDisk(name)
			if !yield(File{Name: name, Content: content}, err) {
				return
			}
		}
	}
}

// planted returns the tree with its names indexed.
func planted(files *Tree) *Tree {
	files.held = map[string]bool{".": true}
	files.folded = map[string]string{}

	for _, name := range slices.Concat(files.names, files.dirs) {
		for ; name != "." && !files.held[name]; name = path.Dir(name) {
			files.held[name] = true
			files.folded[strings.ToLower(name)] = name
		}
	}

	return files
}

// Find says what the tree has under a name: git's names, never the file
// system's, which answers for a name in the wrong case on a Mac.
func (t *Tree) Find(name string) Found {
	if t.held[name] {
		return Found{There: true}
	}

	found := Found{Cased: t.folded[strings.ToLower(name)]}

	// git names a repository inside the tree and lists none of its files.
	for above := path.Dir(name); above != "."; above = path.Dir(above) {
		if _, named := slices.BinarySearch(t.names, above); !named {
			continue
		}

		on, err := os.Lstat(filepath.Join(t.root, filepath.FromSlash(above)))
		if err == nil && on.IsDir() {
			found.Repository = above
		}
	}

	return found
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

// onDisk returns the content of a named file of a checkout, or ErrNoContent
// for a name that has none of its own.
func (t *Tree) onDisk(name string) ([]byte, error) {
	where := filepath.Join(t.root, filepath.FromSlash(name))

	info, err := os.Lstat(where)
	if err != nil {
		return nil, fmt.Errorf("reading a file of the tree: %w", err)
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", name, ErrNoContent)
	}

	content, err := os.ReadFile(where) // #nosec G304 -- the name is one of the tree's own.
	if err != nil {
		return nil, fmt.Errorf("reading a file of the tree: %w", err)
	}

	return content, nil
}

// stored gives the named files of a commit as git writes them out.
func (t *Tree) stored(ctx context.Context, names []string, yield func(File, error) bool) {
	var asked bytes.Buffer

	for _, name := range names {
		if object, has := t.objects[name]; has {
			asked.WriteString(object + "\n")
		}
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	// #nosec G204 -- the arguments are this package's own.
	command := exec.CommandContext(ctx, "git", "-C", t.root, "cat-file", "--batch")
	command.Stdin = &asked

	// git's standard error is a pipe the run writes to as well: its mark
	// there parts what git said before a stop from what it says of it.
	heard, speaks, err := os.Pipe()
	if err != nil {
		yield(File{}, fmt.Errorf("git cat-file: %w: %w", err, ErrGit))

		return
	}

	defer func() { _ = heard.Close() }()

	command.Stderr = speaks

	said := make(chan string, 1)

	go func() {
		// To the mark, or to the end when git ended by itself.
		words, _ := bufio.NewReader(heard).ReadString(mark[0])

		said <- strings.TrimSuffix(words, mark)
	}()

	answers, err := command.StdoutPipe()
	if err == nil {
		err = command.Start()
	}

	if err != nil {
		_ = speaks.Close()

		yield(File{}, fmt.Errorf("git cat-file: %w: %w", err, ErrGit))

		return
	}

	wanted, err := t.answered(bufio.NewReader(answers), names, yield)
	if !wanted || err != nil {
		// git is still writing what nobody reads any more, and would wait
		// on it for ever. Behind a launcher, as on Windows, stopping the
		// launcher leaves git itself running: it ends when what it writes
		// to is closed, and on Windows says that it could not write. Wait
		// closes it too late: only once all that is asked is written to git.
		_, _ = speaks.WriteString(mark)

		stop()

		_ = answers.Close()
	}

	_ = speaks.Close()

	if gone := command.Wait(); wanted && err == nil {
		err = gone
	}

	if !wanted || err == nil {
		return
	}

	if more := strings.TrimSpace(<-said); more != "" {
		err = fmt.Errorf("%w: %s", err, more)
	}

	yield(File{}, fmt.Errorf("git cat-file: %w: %w", err, ErrGit))
}

// mark is what a run writes on git's standard error when it stops git: a
// byte no message of git's holds.
const mark = "\x00"

// answered gives each named file from what `git cat-file --batch` answers,
// and returns false once the reader wants no more.
func (t *Tree) answered(answers *bufio.Reader, names []string, yield func(File, error) bool) (bool, error) {
	for _, name := range names {
		if _, has := t.objects[name]; !has {
			if !yield(File{Name: name}, fmt.Errorf("%s: %w", name, ErrNoContent)) {
				return false, nil
			}

			continue
		}

		content, err := answer(answers)
		if err != nil {
			return true, fmt.Errorf("%s: %w", name, err)
		}

		if !yield(File{Name: name, Content: content}, nil) {
			return false, nil
		}
	}

	return true, nil
}

// errNoObject is a line of `git cat-file --batch` that starts no object: of
// one git does not have, it says so there.
var errNoObject = errors.New("is no object")

// answer reads one object of what `git cat-file --batch` answers: a line
// with its name, its type and its size, then its content and a line feed.
func answer(answers *bufio.Reader) ([]byte, error) {
	line, err := answers.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("the line of an object: %w", err)
	}

	fields := strings.Fields(line)
	if len(fields) != entryFields {
		return nil, fmt.Errorf("%q: %w", strings.TrimSpace(line), errNoObject)
	}

	size, err := strconv.Atoi(fields[2])
	if err != nil {
		return nil, fmt.Errorf("%q: %w", strings.TrimSpace(line), errNoObject)
	}

	content := make([]byte, size)
	if _, err := io.ReadFull(answers, content); err != nil {
		return nil, fmt.Errorf("the content of an object: %w", err)
	}

	if _, err := answers.Discard(1); err != nil {
		return nil, fmt.Errorf("the end of an object: %w", err)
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
	// A short id that a file or a tree shares with a commit is the commit's,
	// where a commit is what is named.
	command := exec.CommandContext(ctx, "git",
		append([]string{"-C", dir, "-c", "core.disambiguate=committish", subcommand}, arguments...)...)

	var said bytes.Buffer

	command.Stderr = &said

	out, err := command.Output()
	if err == nil {
		return out, nil
	}

	return nil, &gitError{subcommand: subcommand, ended: err, said: strings.TrimSpace(said.String())}
}

// walk gives a tree that is no repository its names: every file under its
// directory, and every directory.
func (t *Tree) walk() error {
	t.names = []string{}

	err := filepath.WalkDir(t.root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			t.unread = append(t.unread, fmt.Errorf("reading a directory of the tree: %w", err))

			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		relative, err := filepath.Rel(t.root, file)
		if err != nil {
			return fmt.Errorf("naming a file of the directory: %w", err)
		}

		if entry.IsDir() {
			t.dirs = append(t.dirs, filepath.ToSlash(relative))
		} else {
			t.names = append(t.names, filepath.ToSlash(relative))
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("walking the directory: %w", err)
	}

	slices.Sort(t.names)

	return nil
}
