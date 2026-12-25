// Package config reads the configuration files of a run and merges them.
package config

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.farcloser.world/toml"
)

// ErrInvalid is a configuration file that was read and cannot be used: it is
// not TOML, has a key the configuration does not, or a value its key cannot
// take. A file that could not be read is the file system's own error.
var ErrInvalid = errors.New("invalid configuration")

const (
	defaultAgain    = 60 * time.Second
	defaultTimeout  = 20 * time.Second
	defaultParallel = 2
	maxPort         = 65535
)

// Pattern is one regular expression of an `exclude` or `exclude_path` list.
type Pattern struct {
	Expression *regexp.Regexp
	// File is the configuration file the pattern was read from, as the run named it.
	File string
}

// Host is the pace of one host.
type Host struct {
	// Interval is the least time between two requests; zero is no such time.
	Interval time.Duration
	// Parallel is the most requests at once.
	Parallel int
}

// Config is the configuration of a run.
type Config struct {
	Exclude     []Pattern
	ExcludePath []Pattern
	Again       time.Duration
	Timeout     time.Duration
	// Hosts is keyed by a host's name, alone or followed by a port.
	Hosts map[string]Host
}

type file struct {
	Exclude     []string        `toml:"exclude"`
	ExcludePath []string        `toml:"exclude_path"`
	Again       *string         `toml:"again"`
	Timeout     *string         `toml:"timeout"`
	Host        map[string]host `toml:"host"`
}

type host struct {
	Interval *string `toml:"interval"`
	Parallel *int    `toml:"parallel"`
}

// Load reads the files in order and merges them: lists are joined, tables are
// merged, and for a single value the later file wins. With no file it is the
// defaults.
func Load(files []string) (*Config, error) {
	merged := &Config{Again: defaultAgain, Timeout: defaultTimeout, Hosts: map[string]Host{}}

	for _, name := range files {
		src, err := os.ReadFile(name) // #nosec G304 -- the file is the one the run was told to read.
		if err != nil {
			return nil, fmt.Errorf("reading the configuration: %w", err)
		}

		var read file
		if err := toml.Decode(src, &read); err != nil {
			return nil, fmt.Errorf("%s: %w: %w", name, err, ErrInvalid)
		}

		if err := merged.merge(name, &read); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}

	return merged, nil
}

// Pace returns the pace of a host, named as a link writes it and with its
// port: that of the name with the port, else that of the name alone, else
// the default.
func (c *Config) Pace(name, port string) Host {
	if pace, own := c.Hosts[name+":"+port]; own {
		return pace
	}

	if pace, own := c.Hosts[name]; own {
		return pace
	}

	return Host{Parallel: defaultParallel}
}

func (c *Config) merge(name string, read *file) error {
	exclude, err := patterns(name, "exclude", read.Exclude)
	if err != nil {
		return err
	}

	excludePath, err := patterns(name, "exclude_path", read.ExcludePath)
	if err != nil {
		return err
	}

	c.Exclude = append(c.Exclude, exclude...)
	c.ExcludePath = append(c.ExcludePath, excludePath...)

	if err := duration("again", read.Again, 0, &c.Again); err != nil {
		return err
	}

	// A request with no time to answer in is never answered.
	if err := duration("timeout", read.Timeout, 1, &c.Timeout); err != nil {
		return err
	}

	return c.paces(read.Host)
}

// paces merges the host tables of a file into those of the files before it.
func (c *Config) paces(read map[string]host) error {
	hosts := maps.Clone(c.Hosts)

	for key, table := range read {
		if err := hostName(key); err != nil {
			return err
		}

		pace, known := hosts[key]
		if !known {
			pace.Parallel = defaultParallel
		}

		if err := duration("host."+strconv.Quote(key)+".interval", table.Interval, 0, &pace.Interval); err != nil {
			return err
		}

		if table.Parallel != nil {
			if *table.Parallel < 1 {
				return fmt.Errorf("host.%q.parallel: %d is less than 1: %w", key, *table.Parallel, ErrInvalid)
			}

			pace.Parallel = *table.Parallel
		}

		hosts[key] = pace
	}

	c.Hosts = hosts

	return nil
}

func patterns(name, key string, written []string) ([]Pattern, error) {
	compiled := make([]Pattern, 0, len(written))

	for _, expression := range written {
		re, err := regexp.Compile(expression)
		if err != nil {
			return nil, fmt.Errorf("%s: %w: %w", key, err, ErrInvalid)
		}

		compiled = append(compiled, Pattern{Expression: re, File: name})
	}

	return compiled, nil
}

func duration(key string, written *string, least time.Duration, into *time.Duration) error {
	if written == nil {
		return nil
	}

	parsed, err := time.ParseDuration(*written)
	if err != nil {
		return fmt.Errorf("%s: %w: %w", key, err, ErrInvalid)
	}

	if parsed < least {
		return fmt.Errorf("%s: %s is too short: %w", key, *written, ErrInvalid)
	}

	*into = parsed

	return nil
}

// hostName holds a `host` table's key to a host's name as a link writes it,
// in lower case, alone or followed by a port.
func hostName(key string) error {
	parsed, err := url.Parse("//" + key)
	if err != nil || parsed.Host != key || parsed.Hostname() == "" || key != strings.ToLower(key) {
		return fmt.Errorf("host.%q: not a host's name in lower case, alone or followed by a port: %w", key, ErrInvalid)
	}

	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > maxPort {
			return fmt.Errorf("host.%q: %s is no port: %w", key, port, ErrInvalid)
		}
	} else if strings.HasSuffix(key, ":") {
		return fmt.Errorf("host.%q: a port is missing after the colon: %w", key, ErrInvalid)
	}

	return nil
}
