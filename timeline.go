package main

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// parseOptions carries the two things a log line does not tell you: which
// timezone a bare timestamp is in, and which year a syslog line belongs to.
type parseOptions struct {
	Location *time.Location
	Year     int
}

type parser struct {
	name  string
	parse func(line string, opts parseOptions) (time.Time, bool)
}

// parsers are tried in this order. The specific shapes come first: a line that
// starts with a full date is never a syslog line, but a syslog line can look
// like a lot of things if you are careless.
var parsers = []parser{
	{"rfc3339", parseRFC3339},
	{"iso", parseISO},
	{"iso-nocolon", parseISONoColon},
	{"syslog", parseSyslog},
	{"apache", parseApache},
	{"epoch", parseEpoch},
	{"embedded", parseEmbedded},
}

// parseTime reads a whole value, which is what -since and -until are.
func parseTime(v string, opts parseOptions) (time.Time, error) {
	for _, p := range parsers {
		if ts, ok := p.parse(v, opts); ok {
			return ts, nil
		}
	}
	// A bare date is a whole day, which is a useful thing to type.
	if t, err := time.ParseInLocation("2006-01-02", v, opts.Location); err == nil {
		return t, nil
	}
	// A syslog time with no host after it, which is how a person types a
	// bound taken from a syslog line.
	if t, err := time.ParseInLocation("Jan _2 15:04:05", v, opts.Location); err == nil {
		return time.Date(opts.Year, t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, opts.Location), nil
	}
	return time.Time{}, &timeError{v}
}

type timeError struct{ v string }

func (e *timeError) Error() string { return "cannot read a time from " + strconv.Quote(e.v) }

// parseLine finds the time at the front of a log line.
func parseLine(line string, opts parseOptions) (time.Time, string, bool) {
	for _, p := range parsers {
		if ts, ok := p.parse(line, opts); ok {
			return ts, p.name, true
		}
	}
	return time.Time{}, "", false
}

var rfc3339Re = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))`)

func parseRFC3339(line string, _ parseOptions) (time.Time, bool) {
	m := rfc3339Re.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	v := strings.Replace(m[1], " ", "T", 1)
	ts, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

var isoRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2}(?:\.\d+)?)`)

func parseISO(line string, opts parseOptions) (time.Time, bool) {
	m := isoRe.FindStringSubmatchIndex(line)
	if m == nil {
		return time.Time{}, false
	}
	// A timestamp that carries its own offset belongs to the parser that
	// understands the offset. Reading it here would quietly move it into the
	// machine's timezone, which is the kind of wrong that looks right.
	if rest := line[m[1]:]; offsetRe.MatchString(rest) {
		return time.Time{}, false
	}
	datePart := line[m[2]:m[3]]
	timePart := line[m[4]:m[5]]
	layout := "2006-01-02 15:04:05"
	v := datePart + " " + timePart
	if strings.Contains(timePart, ".") {
		layout = "2006-01-02 15:04:05.999999999"
	}
	ts, err := time.ParseInLocation(layout, v, opts.Location)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

var offsetRe = regexp.MustCompile(`^[+-]\d{2}:?\d{2}`)

// journalctl short-iso prints an offset without a colon: 2026-12-17T09:00:00+0200
var isoNoColonRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?[+-]\d{4})`)

func parseISONoColon(line string, _ parseOptions) (time.Time, bool) {
	m := isoNoColonRe.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	layout := "2006-01-02T15:04:05-0700"
	if strings.Contains(m[1], ".") {
		layout = "2006-01-02T15:04:05.999999999-0700"
	}
	ts, err := time.Parse(layout, m[1])
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

// syslog prints no year at all: "Dec 17 09:00:00 host prog[1]: message".
var syslogRe = regexp.MustCompile(`^([A-Z][a-z]{2}) ([ \d]\d) (\d{2}:\d{2}:\d{2}) `)

var months = map[string]time.Month{
	"Jan": time.January, "Feb": time.February, "Mar": time.March, "Apr": time.April,
	"May": time.May, "Jun": time.June, "Jul": time.July, "Aug": time.August,
	"Sep": time.September, "Oct": time.October, "Nov": time.November, "Dec": time.December,
}

func parseSyslog(line string, opts parseOptions) (time.Time, bool) {
	m := syslogRe.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	month, ok := months[m[1]]
	if !ok {
		return time.Time{}, false
	}
	day, err := strconv.Atoi(strings.TrimSpace(m[2]))
	if err != nil {
		return time.Time{}, false
	}
	hms := strings.Split(m[3], ":")
	h, _ := strconv.Atoi(hms[0])
	min, _ := strconv.Atoi(hms[1])
	sec, _ := strconv.Atoi(hms[2])
	year := opts.Year
	if year == 0 {
		year = time.Now().In(opts.Location).Year()
	}
	return time.Date(year, month, day, h, min, sec, 0, opts.Location), true
}

// A web server log: 17/Dec/2026:09:00:00 +0200
var apacheRe = regexp.MustCompile(`(\d{2})/([A-Z][a-z]{2})/(\d{4}):(\d{2}):(\d{2}):(\d{2}) ([+-]\d{4})`)

func parseApache(line string, _ parseOptions) (time.Time, bool) {
	m := apacheRe.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	month, ok := months[m[2]]
	if !ok {
		return time.Time{}, false
	}
	day, _ := strconv.Atoi(m[1])
	year, _ := strconv.Atoi(m[3])
	h, _ := strconv.Atoi(m[4])
	min, _ := strconv.Atoi(m[5])
	sec, _ := strconv.Atoi(m[6])
	zone := m[7]
	loc, err := time.Parse("-0700", zone)
	if err != nil {
		return time.Time{}, false
	}
	// The line's own offset is what matters, so the time is built in it.
	return time.Date(year, month, day, h, min, sec, 0, loc.Location()), true
}

// Some logs put the time after a program name rather than at the start of the
// line: "update-alternatives 2026-12-12 03:06:31: link group nodejs updated".
// The date has to be near the front, or a message that merely mentions a date
// would be mistaken for an event.
var embeddedRe = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2}:\d{2})\b`)

func parseEmbedded(line string, opts parseOptions) (time.Time, bool) {
	head := line
	if len(head) > 80 {
		head = head[:80]
	}
	m := embeddedRe.FindStringSubmatch(head)
	if m == nil {
		return time.Time{}, false
	}
	ts, err := time.ParseInLocation("2006-01-02 15:04:05", m[1]+" "+m[2], opts.Location)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

// A leading epoch, which is what some tools print: 1765962000 something
var epochRe = regexp.MustCompile(`^(\d{10})(?:\.\d+)?\s`)

func parseEpoch(line string, _ parseOptions) (time.Time, bool) {
	m := epochRe.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(sec, 0).UTC(), true
}
