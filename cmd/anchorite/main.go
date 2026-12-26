// Command anchorite checks the links of a repository's Markdown and HTML.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"go.farcloser.world/anchorite/internal/report"
	"go.farcloser.world/anchorite/internal/run"
)

// version is stamped by the build (-X main.version).
var version = "dev"

const usage = `usage:
  anchorite list [-config file]... [-format text|json] [path]...
  anchorite version

list reports every link the files of the tree write, with what it resolves
to and whether it would be asked, and asks nothing. A path is a file or a
directory of the tree; with none, the whole tree is read.
`

// files is the -config flag: each use adds a file.
type files []string

func (f *files) String() string { return fmt.Sprint(*f) }

func (f *files) Set(name string) error {
	*f = append(*f, name)

	return nil
}

func main() {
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
	var configs files

	flags := flag.NewFlagSet("anchorite list", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { _, _ = io.WriteString(stderr, usage) }
	flags.Var(&configs, "config", "")

	format := flags.String("format", string(report.Text), "")

	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return run.Complete
		}

		return run.Incomplete
	}

	if *format != string(report.Text) && *format != string(report.JSON) {
		_, _ = fmt.Fprintf(stderr, "anchorite: -format %s: neither text nor json\n%s", *format, usage)

		return run.Incomplete
	}

	return run.List(ctx, run.Options{
		Dir:     ".",
		Configs: configs,
		Paths:   flags.Args(),
		Format:  report.Format(*format),
	}, stdout, stderr)
}
