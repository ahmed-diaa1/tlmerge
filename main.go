// Package main is tlmerge: one timeline out of a pile of log files.
//
// An incident gives you auth.log, syslog, a web server log, a journal dump.
// Every one of them is already in time order. Together they are not, and the
// question is always the same: what happened first. Building that by hand is
// slow, and the part people get wrong is the lines they quietly drop because a
// timestamp did not look like the one they were grepping for.
//
// tlmerge reads the files, parses what it can, keeps the original line beside
// the time it came from, and prints one ordered list with the file and line
// number it came from. Lines it cannot parse are counted, named, and shown on
// request. Nothing is dropped without being counted.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const version = "0.1.0"

// Event is one line that carried a time, with enough provenance to go back to
// the file it came from.
type Event struct {
	Time   time.Time `json:"time"`
	Source string    `json:"source"`
	Line   int       `json:"line"`
	Format string    `json:"format"`
	Text   string    `json:"text"`
}

// Unparsed is one line that did not carry a time this tool understands.
type Unparsed struct {
	Source string `json:"source"`
	Line   int    `json:"line"`
	Text   string `json:"text"`
}

// Source is one input file and what became of it.
type Source struct {
	Path     string `json:"path"`
	Lines    int    `json:"lines"`
	Events   int    `json:"events"`
	Unparsed int    `json:"unparsed"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "tlmerge: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("tlmerge", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `tlmerge `+version+`

Reads log files and prints one timeline, oldest first, with the file and line
number each entry came from.

  tlmerge [flags] file [file ...]

  -since 2026-12-17T09:00:00Z   drop events before this time
  -until 2026-12-17T10:00:00Z   drop events at or after this time
  -tz Africa/Cairo              timezone for timestamps that carry none
  -year 2026                    year for syslog lines, which print no year
  -json                         machine readable output
  -unparsed                     also print the lines that carried no time
  -source name=path             label a file, for stdin or for a renamed copy
`)
	}
	var (
		since     = fs.String("since", "", "drop events before this time")
		until     = fs.String("until", "", "drop events at or after this time")
		tzName    = fs.String("tz", "", "timezone for timestamps that carry none (default: this machine)")
		year      = fs.Int("year", 0, "year for syslog lines, which print no year (default: the current year)")
		asJSON    = fs.Bool("json", false, "machine readable output")
		showUn    = fs.Bool("unparsed", false, "also print lines that carried no time")
		sourceArg stringList
	)
	fs.Var(&sourceArg, "source", "label a file as name=path")

	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Println("tlmerge " + version)
		return nil
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 && len(sourceArg) == 0 {
		fs.Usage()
		return fmt.Errorf("no input files")
	}

	loc := time.Local
	if *tzName != "" {
		l, err := time.LoadLocation(*tzName)
		if err != nil {
			return fmt.Errorf("unknown timezone %q: %v", *tzName, err)
		}
		loc = l
	}
	opts := parseOptions{Location: loc, Year: *year}
	if opts.Year == 0 {
		opts.Year = time.Now().In(loc).Year()
	}

	from, err := parseBound(*since, loc)
	if err != nil {
		return fmt.Errorf("-since: %v", err)
	}
	to, err := parseBound(*until, loc)
	if err != nil {
		return fmt.Errorf("-until: %v", err)
	}

	type input struct {
		label string
		path  string
	}
	var inputs []input
	for _, s := range sourceArg {
		parts := strings.SplitN(s, "=", 2)
		if len(parts) != 2 {
			return fmt.Errorf("-source wants name=path, got %q", s)
		}
		inputs = append(inputs, input{label: parts[0], path: parts[1]})
	}
	for _, p := range fs.Args() {
		inputs = append(inputs, input{label: p, path: p})
	}

	var events []Event
	var unparsed []Unparsed
	var sources []Source
	for _, in := range inputs {
		ev, un, src, err := readSource(in.path, in.label, opts, from, to)
		if err != nil {
			return err
		}
		events = append(events, ev...)
		unparsed = append(unparsed, un...)
		sources = append(sources, src)
	}

	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].Time.Equal(events[j].Time) {
			return events[i].Time.Before(events[j].Time)
		}
		if events[i].Source != events[j].Source {
			return events[i].Source < events[j].Source
		}
		return events[i].Line < events[j].Line
	})

	if *asJSON {
		out := map[string]any{
			"tool":     "tlmerge",
			"version":  version,
			"events":   events,
			"unparsed": unparsed,
			"sources":  sources,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}

	for _, e := range events {
		fmt.Printf("%s  %s:%d  %s\n", e.Time.UTC().Format("2006-01-02 15:04:05Z"), e.Source, e.Line, e.Text)
	}

	total := 0
	for _, s := range sources {
		total += s.Unparsed
	}
	fmt.Fprintf(os.Stderr, "\n%d events from %d files", len(events), len(sources))
	if total > 0 {
		fmt.Fprintf(os.Stderr, ", %d lines carried no time they could be read from", total)
	}
	fmt.Fprintln(os.Stderr)
	for _, s := range sources {
		if s.Unparsed > 0 {
			fmt.Fprintf(os.Stderr, "  %s: %d of %d lines unparsed\n", s.Path, s.Unparsed, s.Lines)
		}
	}

	if *showUn && len(unparsed) > 0 {
		fmt.Fprintln(os.Stderr, "\nlines with no readable time:")
		for _, u := range unparsed {
			fmt.Fprintf(os.Stderr, "  %s:%d  %s\n", u.Source, u.Line, u.Text)
		}
	}
	return nil
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func parseBound(v string, loc *time.Location) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	return parseTime(v, parseOptions{Location: loc, Year: time.Now().In(loc).Year()})
}

func readSource(path, label string, opts parseOptions, from, to time.Time) ([]Event, []Unparsed, Source, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, Source{}, err
	}
	src := Source{Path: label}
	if label == "" {
		src.Path = filepath.Base(path)
	}
	var events []Event
	var unparsed []Unparsed
	for i, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		src.Lines++
		ts, format, ok := parseLine(line, opts)
		if !ok {
			src.Unparsed++
			unparsed = append(unparsed, Unparsed{Source: src.Path, Line: i + 1, Text: line})
			continue
		}
		if !from.IsZero() && ts.Before(from) {
			continue
		}
		if !to.IsZero() && !ts.Before(to) {
			continue
		}
		events = append(events, Event{Time: ts, Source: src.Path, Line: i + 1, Format: format, Text: line})
		src.Events++
	}
	return events, unparsed, src, nil
}
