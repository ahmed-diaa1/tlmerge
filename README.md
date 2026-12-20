# tlmerge

An incident gives you `auth.log`, `syslog`, a web server log, a journal dump.
Each one is already in time order. Together they are not, and the first
question is always the same: what happened first.

Everyone builds that by hand with a `grep` per file and a `sort`, and the part
that goes wrong is quiet: a timestamp in a shape your `sort` did not expect, a
line that gets dropped because it did not match, and a timeline that looks
complete while missing the entry that mattered.

tlmerge reads the files, parses what it can, keeps the original line beside the
time it came from, and prints one ordered list with the file and the line
number. Lines it cannot read a time from are counted, named per file, and shown
on request. Nothing disappears without a count.

```
$ tlmerge -tz Africa/Cairo -since "2026-12-12 03:00:00" /var/log/dpkg.log /var/log/alternatives.log
2026-12-12 01:06:05Z  /var/log/dpkg.log:11076  2026-12-12 03:06:05 startup archives unpack
2026-12-12 01:06:05Z  /var/log/dpkg.log:11077  2026-12-12 03:06:05 upgrade coreutils:amd64 8.32-4.1ubuntu1.3 8.32-4.1ubuntu1.4
2026-12-12 01:06:05Z  /var/log/dpkg.log:11078  2026-12-12 03:06:05 status half-configured coreutils:amd64 8.32-4.1ubuntu1.3
2026-12-12 01:06:06Z  /var/log/alternatives.log:204  update-alternatives 2026-12-12 03:06:06: run with --install /usr/sbin/rmt rmt /usr/sbin/rmt-tar 50 ...
```

That run is real, on the machine this tool was written on. Two files, two
different timestamp shapes, one list, and the local time in the file is kept in
the text while the time in front is UTC.

## The part that matters

Point it at a file whose lines carry no time and it says so instead of printing
an empty list and moving on:

```
$ tlmerge -tz Africa/Cairo /var/log/fontconfig.log

0 events from 1 files, 72 lines carried no time they could be read from
  /var/log/fontconfig.log: 72 of 72 lines unparsed
```

`-unparsed` prints those lines with their numbers, so a timeline that is
missing something can be checked rather than trusted.

## What it reads

| shape | example | where it comes from |
| --- | --- | --- |
| RFC 3339 | `2026-12-17T11:00:00+02:00` | journalctl, most modern tools |
| ISO, no zone | `2026-12-17 11:00:00` | dpkg.log, apt, many applications |
| ISO, offset without a colon | `2026-12-17T11:00:00+0200` | journalctl `short-iso` |
| syslog | `Dec 17 11:00:00 host sshd[42]: ...` | auth.log, syslog |
| web server | `17/Dec/2026:11:00:00 +0200` | nginx, apache combined |
| epoch seconds | `1765962000 conn=1` | structured logs that print a number |
| time after a program name | `update-alternatives 2026-12-12 03:06:31: ...` | alternatives.log |

A timestamp with its own offset is never read as if it were local time: that
is a wrong answer that looks right, and there is a test for it.

Two things a log line does not tell you, and the flags that supply them:

- `-tz` is the timezone for timestamps that carry none. The default is the
  machine's own.
- `-year` is the year for syslog lines, which print no year at all. The default
  is the current year.

## Flags

```
-since 2026-12-17T09:00:00Z   drop events before this time
-until 2026-12-17T10:00:00Z   drop events at or after this time
-tz Africa/Cairo              timezone for timestamps that carry none
-year 2026                    year for syslog lines
-json                         machine readable output
-unparsed                     also print the lines that carried no time
-source name=path             label a file, for stdin or for a renamed copy
```

A bare date works too: `-since 2026-12-17` means midnight at the start of that
day.

## What it does not do

- No multi-line entries. A stack trace is one event with its continuation lines
  counted as unparsed, and the counts tell you how many.
- No rotation handling: `auth.log.1` and `auth.log` are two files, and you pass
  both.
- No deduplication. Two files that logged the same event produce two entries,
  because deciding they are the same is a judgement the tool should not make
  for you.
- No interpretation. It orders events, it does not score them.

## Building and testing

```
go build -o tlmerge .
go test ./...
```

Standard library only. Go 1.22 or newer. The tests carry one line per format,
and the lines that came from a real file on a real machine say which file.

## Continuous integration

`ci.yml` runs `go vet`, `go test` and a build. It is not at
`.github/workflows/` because the token used to publish this repository cannot
create workflow files, and GitHub rejects the whole push when one is included.
Move it in with:

```
mkdir -p .github/workflows && git mv ci.yml .github/workflows/ci.yml
```

## License

MIT
