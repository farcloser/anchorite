// Package run is a run of anchorite, from the files of a tree to the report.
package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.farcloser.world/anchorite/internal/ask"
	"go.farcloser.world/anchorite/internal/config"
	"go.farcloser.world/anchorite/internal/extract"
	"go.farcloser.world/anchorite/internal/judge"
	"go.farcloser.world/anchorite/internal/report"
	"go.farcloser.world/anchorite/internal/resolve"
	"go.farcloser.world/anchorite/internal/tree"
)

const (
	// Complete is the exit status of a run that read everything it was asked to,
	// and holds no link.
	Complete = 0
	// Held is the exit status of a run that read everything, and holds a link.
	Held = 1
	// Incomplete is the exit status of a run that could not: a configuration
	// that does not parse, a file that could not be read.
	Incomplete = 2
)

var (
	// ErrNoFile is a path the run was given that names nothing in the tree.
	ErrNoFile = errors.New("no such file in the tree")
	// ErrInterrupted is a run that was told to stop before its end.
	ErrInterrupted = errors.New("interrupted")
	// ErrToken is a run whose token GitHub does not take.
	ErrToken = errors.New(ask.Rejected)
)

// Options is what a run was told.
type Options struct {
	// Dir is the directory the run starts in.
	Dir string
	// Configs is the configuration files, in the order they are merged.
	Configs []string
	// Paths is the files and directories to read; none is the whole tree.
	Paths  []string
	Format report.Format
	// Offline is a check that asks no host, and Patience how long one that
	// does may take.
	Offline  bool
	Patience time.Duration
	// Version is the command's, which a request names.
	Version string
	// Base is the commit a check starts from, when it has one.
	Base string
	// Token, API and Server are the environment's GH_TOKEN,
	// GITHUB_GRAPHQL_URL and GITHUB_SERVER_URL.
	Token, API, Server string
}

// List reports what a check would ask, and asks nothing. It returns the exit
// status.
func List(ctx context.Context, options Options, stdout, stderr io.Writer) int {
	status := Complete
	complain := complaining(&status, stderr)

	found, read := gathered(ctx, options, complain)
	if !read {
		return status
	}

	if err := report.List(stdout, options.Format, found.listing); err != nil {
		complain(err)
	}

	return status
}

// Check asks the links and reports the ones that are not alive. Offline, a
// link to a host is skipped. It returns the exit status.
func Check(ctx context.Context, options Options, stdout, stderr io.Writer) int {
	status := Complete
	complain := complaining(&status, stderr)

	found, read := gathered(ctx, options, complain)
	if !read {
		return status
	}

	listing := found.listing
	replies := map[string]ask.Reply{}
	base := based(ctx, options, found.settings, complain)

	if !options.Offline {
		asked := ask.Web(ctx, ask.Settings{
			Config:   found.settings,
			Patience: options.Patience,
			Agent:    "anchorite/" + options.Version + " (+https://github.com/farcloser/anchorite)",
			GitHub:   github(options, addresses(listing), complain, stderr),
		}, addresses(listing))
		replies = asked.Replies

		if asked.Rejected {
			complain(ErrToken)
		}

		if ctx.Err() != nil {
			complain(ErrInterrupted)
		}
	}

	checking := report.Checking{
		Files: listing.Files, Unused: listing.Unused, Offline: options.Offline, Base: base.commit,
	}
	holds := false

	for _, written := range listing.Places {
		result := report.Result{Place: written}

		switch {
		case written.Excluded != nil || written.Target.Kind == resolve.NotAsked:
		case written.Target.Kind == resolve.Web && options.Offline:
			result.Skipped = true
		case written.Target.Kind == resolve.Web:
			result.Reply = replies[written.Target.Link]
		case written.Target.Kind == resolve.Tree:
			result.Reply = ask.InTree(found.files, written.Target)
		default:
			result.Reply = ask.Unfollowed(written.Target)
		}

		result.Outcome = judge.Of(result.Reply.Answer, base.has[written.Target.Link])
		holds = holds || result.Outcome == judge.Held
		checking.Results = append(checking.Results, result)
	}

	if err := report.Check(stdout, options.Format, checking); err != nil {
		complain(err)
	}

	if status == Complete && holds {
		return Held
	}

	return status
}

// github reads where GitHub is from what the run was told. With no token it
// says once that the links its API answers for are asked as pages.
func github(options Options, asked []string, complain func(error), stderr io.Writer) ask.GitHub {
	hub, err := ask.At(options.Token, options.API, options.Server)
	if err != nil {
		complain(err)

		return hub
	}

	if options.Token != "" {
		return hub
	}

	if slices.ContainsFunc(asked, hub.Shaped) {
		// Nothing is left to tell a failure to write this to.
		_, _ = io.WriteString(stderr, "anchorite: GH_TOKEN is not set: links to GitHub are asked as pages\n")
	}

	return hub
}

// basis is the commit a check starts from: its short id, and the web targets
// its files write.
type basis struct {
	commit string
	has    map[string]bool
}

// based reads the base of a check with the stages that read the checkout,
// under the same configuration, and asks nothing. A check with no base, or
// whose base cannot be read, has none.
func based(ctx context.Context, options Options, settings *config.Config, complain func(error)) basis {
	if options.Base == "" {
		return basis{}
	}

	files, err := tree.At(ctx, options.Dir, options.Base)
	if err != nil {
		complain(fmt.Errorf("-base %w", err))

		return basis{}
	}

	base := basis{commit: files.Commit(), has: map[string]bool{}}

	// A base is as large as the tree: of what it writes, only the targets
	// are kept.
	read(ctx, files, settings, nil, complain, func(written report.Place) {
		// A link an exclusion takes is no link of the base's, as it is none
		// of the checkout's.
		if written.Excluded == nil && written.Target.Kind == resolve.Web {
			base.has[written.Target.Link] = true
		}
	})

	return base
}

// addresses returns the web targets a run asks, each once, in the order the
// tree writes them.
func addresses(listing report.Listing) []string {
	var asked []string

	seen := map[string]bool{}

	for _, written := range listing.Places {
		link := written.Target.Link
		if written.Excluded == nil && written.Target.Kind == resolve.Web && !seen[link] {
			seen[link] = true

			asked = append(asked, link)
		}
	}

	return asked
}

// complaining returns what a run calls with a failure of its own: it says
// so on stderr, and the run is no longer complete.
func complaining(status *int, stderr io.Writer) func(error) {
	return func(err error) {
		*status = Incomplete

		report.Complain(stderr, err)
	}
}

// gathering is what a run starts from: its configuration, the tree it
// starts in, and every place the tree writes a link.
type gathering struct {
	settings *config.Config
	files    *tree.Tree
	listing  report.Listing
}

// gathered returns what a run starts from, or false when the run cannot
// start.
func gathered(ctx context.Context, options Options, complain func(error)) (gathering, bool) {
	settings, err := config.Load(options.Configs)
	if err != nil {
		complain(err)

		return gathering{}, false
	}

	files, err := tree.Open(ctx, options.Dir)
	if err != nil {
		complain(err)

		return gathering{}, false
	}

	for _, unread := range files.Unread() {
		complain(unread)
	}

	return gathering{
		settings: settings, files: files, listing: links(ctx, files, settings, options.Paths, complain),
	}, true
}

// exclusions is the exclude patterns of a run, and which of them took a link
// out.
type exclusions struct {
	patterns []config.Pattern
	used     []bool
}

// of returns the first pattern found in a link as resolved, or nil.
func (e *exclusions) of(link string) *config.Pattern {
	for position, pattern := range e.patterns {
		if pattern.Expression.MatchString(link) {
			e.used[position] = true

			return &e.patterns[position]
		}
	}

	return nil
}

func (e *exclusions) unused() []config.Pattern {
	var none []config.Pattern

	for position, pattern := range e.patterns {
		if !e.used[position] {
			none = append(none, pattern)
		}
	}

	return none
}

// links returns every place a file of the tree that the paths name writes a
// link.
func links(
	ctx context.Context, files *tree.Tree, settings *config.Config, paths []string, complain func(error),
) report.Listing {
	var listing report.Listing

	listing.Files, listing.Unused = read(ctx, files, settings, paths, complain, func(written report.Place) {
		listing.Places = append(listing.Places, written)
	})

	return listing
}

// read reads the files of a tree that the paths name, one at a time, and
// gives each place one of them writes a link to take, in order. It returns
// how many files it read, and the exclusions that took no link out.
func read(
	ctx context.Context, files *tree.Tree, settings *config.Config, paths []string, complain func(error),
	take func(report.Place),
) (int, []config.Pattern) {
	count := 0
	excluded := exclusions{patterns: settings.Exclude, used: make([]bool, len(settings.Exclude))}

	for file, err := range files.Read(ctx, chosen(files, settings, paths, complain)) {
		if err != nil {
			if !errors.Is(err, tree.ErrNoContent) {
				complain(err)
			}

			continue
		}

		count++

		for _, written := range places(file.Name, file.Content) {
			written.Excluded = excluded.of(written.Target.Full)
			take(written)
		}
	}

	// A run on a part of the tree does not say what the rest would match.
	if len(paths) != 0 {
		return count, nil
	}

	return count, excluded.unused()
}

// places returns each place a file writes a link, with what the link
// resolves to there, in the order the file writes them.
func places(name string, content []byte) []report.Place {
	var (
		written []extract.Link
		base    string
	)

	if markdown(name) {
		written = extract.Markdown(content)
	} else {
		written, base, _ = extract.HTML(content)
	}

	found := make([]report.Place, 0, len(written))

	for _, link := range written {
		found = append(found, report.Place{
			File: name, Line: link.Line, Written: link.Text,
			Target: resolve.Resolve(name, base, link.Text),
		})
	}

	return found
}

// chosen returns the names of the files to read: those under one of the
// paths, or all of them when there is no path, that are Markdown or HTML and
// that no exclude_path pattern takes out.
func chosen(files *tree.Tree, settings *config.Config, paths []string, complain func(error)) []string {
	under := named(files, paths, complain)

	var names []string

	for _, name := range files.Names() {
		asked := len(paths) == 0 || slices.ContainsFunc(under, func(root string) bool { return inside(name, root) })
		if !asked || (!markdown(name) && !hypertext(name)) {
			continue
		}

		excluded := func(pattern config.Pattern) bool { return pattern.Expression.MatchString(name) }
		if !slices.ContainsFunc(settings.ExcludePath, excluded) {
			names = append(names, name)
		}
	}

	return names
}

// named returns the names in the tree of the paths a run was given, less
// those that name nothing there.
func named(files *tree.Tree, paths []string, complain func(error)) []string {
	under := make([]string, 0, len(paths))

	for _, given := range paths {
		name, err := files.Name(given)
		if err != nil {
			complain(err)

			continue
		}

		// A path that ends with a slash names a directory.
		directory := strings.HasSuffix(filepath.ToSlash(given), "/")
		holds := func(file string) bool { return inside(file, name) && (file != name || !directory) }

		if name != "." && !slices.ContainsFunc(files.Names(), holds) {
			complain(fmt.Errorf("%s: %w", given, ErrNoFile))

			continue
		}

		under = append(under, name)
	}

	return under
}

// inside tells whether a file of the tree is the named one, or under the
// named directory.
func inside(file, name string) bool {
	return name == "." || file == name || strings.HasPrefix(file, name+"/")
}

func markdown(name string) bool {
	extension := strings.ToLower(path.Ext(name))

	return extension == ".md" || extension == ".markdown"
}

func hypertext(name string) bool {
	extension := strings.ToLower(path.Ext(name))

	return extension == ".html" || extension == ".htm"
}
