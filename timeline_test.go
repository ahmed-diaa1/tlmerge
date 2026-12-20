package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func opts(t *testing.T, tz string) parseOptions {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatalf("timezone %s: %v", tz, err)
	}
	return parseOptions{Location: loc, Year: 2026}
}

// The lines below are the shapes this tool exists to read. Where a line came
// from a real file on the machine it was written on, the comment says which.
func TestParseLineFormats(t *testing.T) {
	cairo := opts(t, "Africa/Cairo")

	cases := []struct {
		name   string
		line   string
		want   string // UTC
		format string
	}{
		{
			name:   "rfc3339 with offset",
			line:   "2026-12-17T09:00:00Z sshd[123]: Accepted publickey for deploy",
			want:   "2026-12-17T09:00:00Z",
			format: "rfc3339",
		},
		{
			name:   "rfc3339 with microseconds",
			line:   "2026-12-17T11:00:00.123456+02:00 host app[7]: started",
			want:   "2026-12-17T09:00:00Z",
			format: "rfc3339",
		},
		{
			// /var/log/dpkg.log on a Debian or Ubuntu machine.
			name:   "dpkg log, date and time with no zone",
			line:   "2026-12-17 11:00:00 status installed man-db:amd64 2.10.2-1",
			want:   "2026-12-17T09:00:00Z",
			format: "iso",
		},
		{
			name:   "journalctl short-iso, offset without a colon",
			line:   "2026-12-17T11:00:00+0200 host systemd[1]: Started Session 3.",
			want:   "2026-12-17T09:00:00Z",
			format: "iso-nocolon",
		},
		{
			name:   "syslog, no year in the line",
			line:   "Dec 17 11:00:00 host sshd[42]: Failed password for root from 203.0.113.7",
			want:   "2026-12-17T09:00:00Z",
			format: "syslog",
		},
		{
			name:   "syslog with a single digit day",
			line:   "Dec  7 11:00:00 host cron[9]: (root) CMD (run-parts /etc/cron.hourly)",
			want:   "2026-12-07T09:00:00Z",
			format: "syslog",
		},
		{
			name:   "nginx combined log",
			line:   `203.0.113.7 - - [17/Dec/2026:11:00:00 +0200] "GET /login HTTP/1.1" 200 512`,
			want:   "2026-12-17T09:00:00Z",
			format: "apache",
		},
		{
			// /var/log/alternatives.log on a Debian or Ubuntu machine: the time
			// comes after the program name.
			name:   "time in the middle of the line",
			line:   "update-alternatives 2026-12-17 11:00:00: link group nodejs updated to point to /usr/bin/node",
			want:   "2026-12-17T09:00:00Z",
			format: "embedded",
		},
		{
			name:   "a date far into a message is not an event time",
			line:   strings.Repeat("x", 90) + " 2026-12-17 11:00:00",
			want:   "",
			format: "",
		},
		{
			name:   "leading epoch seconds",
			line:   "1765962000 conn=1 op=handshake",
			want:   "2025-12-17T09:00:00Z",
			format: "epoch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts, format, ok := parseLine(tc.line, cairo)
			if tc.want == "" {
				if ok {
					t.Fatalf("parsed a line it should have refused: %q", tc.line)
				}
				return
			}
			if !ok {
				t.Fatalf("did not parse: %q", tc.line)
			}
			if got := ts.UTC().Format(time.RFC3339); got != tc.want {
				t.Errorf("time %s, want %s", got, tc.want)
			}
			if format != tc.format {
				t.Errorf("format %s, want %s", format, tc.format)
			}
		})
	}
}

func TestLinesWithNoTimeAreNotParsed(t *testing.T) {
	o := opts(t, "Africa/Cairo")
	for _, line := range []string{
		"-- continuation of the previous entry",
		"  ",
		"a line of prose",
		"root:x:0:0:root:/root:/bin/bash",
	} {
		if _, _, ok := parseLine(line, o); ok {
			t.Errorf("parsed a line that carries no time: %q", line)
		}
	}
}

func TestSyslogYearComesFromTheOption(t *testing.T) {
	o := opts(t, "Africa/Cairo")
	o.Year = 2019
	ts, _, ok := parseLine("Dec 17 11:00:00 host sshd[1]: x", o)
	if !ok {
		t.Fatal("did not parse")
	}
	if ts.Year() != 2019 {
		t.Errorf("year %d, want 2019", ts.Year())
	}
}

func TestParseTimeForBounds(t *testing.T) {
	o := opts(t, "Africa/Cairo")
	for _, v := range []string{"2026-12-17", "2026-12-17T09:00:00Z", "2026-12-17 11:00:00", "Dec 17 11:00:00"} {
		if _, err := parseTime(v, o); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	if _, err := parseTime("last tuesday", o); err == nil {
		t.Error("accepted a value that is not a time")
	}
}

func writeTemp(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadSourceCountsWhatItCannotRead(t *testing.T) {
	body := strings.Join([]string{
		"2026-12-17 11:00:00 status installed a:amd64 1",
		"this line has no time at all",
		"",
		"Dec 17 11:00:01 host app[1]: something",
	}, "\n")
	path := writeTemp(t, "dpkg.log", body)

	events, unparsed, src, err := readSource(path, "dpkg.log", opts(t, "Africa/Cairo"), time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Errorf("%d events, want 2", len(events))
	}
	if len(unparsed) != 1 {
		t.Errorf("%d unparsed, want 1", len(unparsed))
	}
	if unparsed[0].Line != 2 {
		t.Errorf("unparsed line number %d, want 2", unparsed[0].Line)
	}
	if src.Lines != 3 {
		t.Errorf("counted %d lines, want 3 (blank lines are not lines)", src.Lines)
	}
	if src.Unparsed != 1 || src.Events != 2 {
		t.Errorf("source counts are %+v", src)
	}
}

func TestBoundsFilter(t *testing.T) {
	body := strings.Join([]string{
		"2026-12-17 10:00:00 before",
		"2026-12-17 11:00:00 inside",
		"2026-12-17 12:00:00 after",
	}, "\n")
	path := writeTemp(t, "a.log", body)
	o := opts(t, "Africa/Cairo")
	from, _ := parseTime("2026-12-17 11:00:00", o)
	to, _ := parseTime("2026-12-17 12:00:00", o)

	events, _, _, err := readSource(path, "a.log", o, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || !strings.Contains(events[0].Text, "inside") {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
}

func TestMissingFileIsAnError(t *testing.T) {
	if _, _, _, err := readSource("/does/not/exist.log", "x", opts(t, "UTC"), time.Time{}, time.Time{}); err == nil {
		t.Fatal("reading a missing file did not fail")
	}
}
