// Command anchorite checks the links of a repository's Markdown and HTML.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"go.farcloser.world/anchorite/internal/report"
	"go.farcloser.world/anchorite/internal/run"
)

// version is stamped by the build (-X main.version).
var version = "dev"

const usage = `usage:
  anchorite check [-config file]... [-base commit] [-offline]
                  [-patience duration] [-format text|json] [path]...
  anchorite list [-config file]... [-format text|json] [path]...
  anchorite version

check asks the links, and reports the ones that are not alive: dead,
refused or unanswered. Its status is 1 when there is one. A link into the
tree is asked of the tree, and a link to the web of its host, for as long as
-patience allows (5m); -offline asks no host. With -base, a refused or an
unanswered link that the commit has already does not fail the run. With a
token in GH_TOKEN, a link to a repository of GitHub's, or to a commit, a
file, a directory, an issue, a pull request or a tag of one, is asked of
GitHub's API.

list reports every link the files of the tree write, with what it resolves
to and whether it would be asked, and asks nothing. A path is a file or a
directory of the tree; with none, the whole tree is read.
`

// defaultPatience is how long a check may take when it is not told.
const defaultPatience = 5 * time.Minute

// files is the -config flag: each use adds a file.
type files []string

func (f *files) String() string { return fmt.Sprint(*f) }

func (f *files) Set(name string) error {
	*f = append(*f, name)

	return nil
}

func main() {
	// Go's HTTP transports say through package log what a host does that
	// they did not expect, and package log writes to slog's default.
	slog.SetDefault(slog.New(slog.DiscardHandler))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	status := command(ctx, os.Args[1:], os.Stdout, os.Stderr)

	stop()
	os.Exit(status)
}

func command(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	if len(arguments) == 0 {
		_, _ = io.WriteString(stderr, usage)

		return run.Incomplete
	}

	switch arguments[0] {
	case "check":
		return check(ctx, arguments[1:], stdout, stderr)
	case "list":
		return list(ctx, arguments[1:], stdout, stderr)
	case "version":
		if len(arguments) > 1 {
			break
		}

		if _, err := fmt.Fprintln(stdout, version); err != nil {
			return run.Incomplete
		}

		return run.Complete
	case "help", "-h", "-help", "--help":
		_, _ = io.WriteString(stdout, usage)

		return run.Complete
	}

	_, _ = io.WriteString(stderr, usage)

	return run.Incomplete
}

func list(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("anchorite list", flag.ContinueOnError)

	options, status, parsed := told(flags, arguments, stderr)
	if !parsed {
		return status
	}

	return run.List(ctx, options, stdout, stderr)
}

func check(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("anchorite check", flag.ContinueOnError)
	offline := flags.Bool("offline", false, "")
	patience := flags.Duration("patience", defaultPatience, "")
	base := flags.String("base", "", "")

	options, status, parsed := told(flags, arguments, stderr)
	if !parsed {
		return status
	}

	if *patience < 0 {
		_, _ = fmt.Fprintf(stderr, "anchorite: -patience %s: less than no time\n%s", *patience, usage)

		return run.Incomplete
	}

	options.Offline, options.Patience, options.Version, options.Base = *offline, *patience, version, *base
	options.Token, options.API = os.Getenv("GH_TOKEN"), os.Getenv("GITHUB_GRAPHQL_URL")
	options.Server = os.Getenv("GITHUB_SERVER_URL")

	return run.Check(ctx, options, stdout, stderr)
}

// told reads the arguments of a command with the flags every command has,
// and returns what the run was told, or the status to end with.
func told(flags *flag.FlagSet, arguments []string, stderr io.Writer) (options run.Options, status int, parsed bool) {
	var configs files

	flags.SetOutput(stderr)
	flags.Usage = func() { _, _ = io.WriteString(stderr, usage) }
	flags.Var(&configs, "config", "")

	format := flags.String("format", string(report.Text), "")

	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return run.Options{}, run.Complete, false
		}

		return run.Options{}, run.Incomplete, false
	}

	if *format != string(report.Text) && *format != string(report.JSON) {
		_, _ = fmt.Fprintf(stderr, "anchorite: -format %s: neither text nor json\n%s", *format, usage)

		return run.Options{}, run.Incomplete, false
	}

	return run.Options{
		Dir:     ".",
		Configs: configs,
		Paths:   flags.Args(),
		Format:  report.Format(*format),
	}, run.Complete, true
}
