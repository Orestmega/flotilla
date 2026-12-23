package apiserver

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

func TestReadLines(t *testing.T) {
	read := func(text string) (lines []string, rest string) {
		t.Helper()
		// One byte per read: lines must not depend on how the data arrives.
		rest, err := readLines(iotest.OneByteReader(strings.NewReader(text)), func(l string) bool {
			lines = append(lines, l)
			return true
		})
		if err != io.EOF {
			t.Fatalf("unexpected error %v", err)
		}
		return lines, rest
	}
	lines, rest := read("one\n\nтри\r\nunfinished")
	if !slices.Equal(lines, []string{"one", "", "три"}) || rest != "unfinished" {
		t.Errorf("got %q and %q", lines, rest)
	}
	// Endless output without a line break must not be collected for ever.
	huge := strings.Repeat("x", 2*maxLogLine+10)
	lines, rest = read(huge)
	if got := strings.Join(lines, "") + rest; got != huge || len(lines) < 2 || len(rest) >= maxLogLine {
		t.Errorf("a huge line became %d lines and %d bytes, %d in total", len(lines), len(rest), len(got))
	}
	// Reading stops when the receiver does not want more.
	n := 0
	if _, err := readLines(strings.NewReader("a\nb\nc\n"), func(string) bool { n++; return n < 2 }); err == nil || n != 2 {
		t.Errorf("read %d lines, err %v", n, err)
	}
}

func TestSentLinesResume(t *testing.T) {
	numbered := func(from, to int) (out []string) {
		for i := from; i < to; i++ {
			out = append(out, fmt.Sprintf("line %d", i))
		}
		return out
	}
	many := 3*logResumeLines + 7
	for _, tc := range []struct {
		name              string
		sent, again, want []string
	}{
		{"nothing was sent", nil, numbered(0, 3), numbered(0, 3)},
		{"nothing new", numbered(0, 5), numbered(0, 5), nil},
		{"new lines follow", numbered(0, 5), numbered(2, 9), numbered(5, 9)},
		{"repeated lines", []string{"a", "b", "a", "b"}, []string{"a", "b", "a", "b", "a"}, []string{"a"}},
		{"looks similar at first", []string{"a", "b", "a", "c"}, []string{"a", "c", "d"}, []string{"d"}},
		{"more is new than was asked for", numbered(0, 5), numbered(7, 12), numbered(7, 12)},
		{"only the last lines are remembered", numbered(0, many), numbered(many-logResumeLines+4, many+4), numbered(many, many+4)},
	} {
		var s sentLines
		for _, l := range tc.sent {
			if got := s.unseen(l); !slices.Equal(got, []string{l}) {
				t.Fatalf("%s: a first line must pass, got %q", tc.name, got)
			}
		}
		// It has to work more than once: the second time nothing is new.
		for i, want := range [][]string{tc.want, nil} {
			s.reopened()
			var got []string
			for _, l := range tc.again {
				got = append(got, s.unseen(l)...)
			}
			if len(tc.sent) == 0 && i == 0 {
				want = tc.again
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s, connection %d: got %q, want %q", tc.name, i+2, got, want)
			}
		}
		if len(s.recent) > 2*logResumeLines {
			t.Errorf("%s: remembers %d lines", tc.name, len(s.recent))
		}
	}
}

func TestFindStamp(t *testing.T) {
	at := func(zone *time.Location, nsec int) int64 {
		return time.Date(2026, 12, 23, 10, 11, 12, nsec, zone).UnixNano()
	}
	clock := int64(10*time.Hour + 11*time.Minute + 12*time.Second)
	for line, want := range map[string]stamp{
		"2026-12-23T10:11:12.5Z GET /":                                                {stampDated, at(time.UTC, 5e8)},
		"2026-12-23T10:11:12+02:00 GET /":                                             {stampDated, at(time.FixedZone("", 7200), 0)},
		"2026-12-23 10:11:12,250 INFO started":                                        {stampDated, at(time.Local, 25e7)},
		"2026/12/23 10:11:12 listening on :80":                                        {stampDated, at(time.Local, 0)},
		"[flotilla] 2026-12-23T10:11:12-0330 starting":                                {stampDated, at(time.FixedZone("", -12600), 0)},
		"\x1b[2m10:11:12.123\x1b[0m \x1b[32mINFO\x1b[0m":                              {stampClock, clock + 123e6},
		"[10:11:12] ready":                                                            {stampClock, clock},
		`{"level":30,"time":1798020672250,"msg":"hi"}`:                                {stampDated, time.UnixMilli(1798020672250).UnixNano()},
		`{"level":"info","ts":1798020672.25,"msg":"hi"}`:                              {stampDated, time.UnixMilli(1798020672250).UnixNano()},
		`{"msg":"` + strings.Repeat("long ", 30) + `","time":"2026-12-23T10:11:12Z"}`: {stampDated, at(time.UTC, 0)},
		"":                           {},
		"    at main (app.js:10:11)": {},
		"99:99:99 is no time":        {},
		"the backup that was started by the night shift at 10:11:12 is done": {},
	} {
		if got := findStamp(line); got != want {
			t.Errorf("%q: got %+v, want %+v", line, got, want)
		}
	}
}

func TestInTimeOrder(t *testing.T) {
	// Entries are written as "pod line"; without a line it is an event.
	order := func(entries ...string) []string {
		var past []api.LogEntry
		for _, e := range entries {
			pod, line, isLine := strings.Cut(e, " ")
			entry := api.LogEntry{Pod: pod, Event: api.LogStart}
			if isLine {
				entry = api.LogEntry{Pod: pod, Line: &line}
			}
			past = append(past, entry)
		}
		var out []string
		for _, e := range inTimeOrder(past, []string{"a", "b", "silent"}) {
			if e.Line == nil {
				out = append(out, e.Pod)
			} else {
				out = append(out, e.Pod+" "+*e.Line)
			}
		}
		return out
	}
	for name, tc := range map[string]struct{ in, want []string }{
		"without times, no matter who answers first": {
			[]string{"b", "b b1", "a", "a a1", "b b2"},
			[]string{"a", "a a1", "b", "b b1", "b b2"},
		},
		"by time, with stack traces and events": {
			[]string{"a", "b", "a 10:00:01 boom", "a   at main.js", "b 10:00:00 one", "b 10:00:02 two", "a 10:00:03 end"},
			[]string{"b", "b 10:00:00 one", "a", "a 10:00:01 boom", "a   at main.js", "b 10:00:02 two", "a 10:00:03 end"},
		},
		"the agent's own dates do not count": {
			[]string{"a [flotilla] 2026-01-01T12:00:00+02:00 starting", "b [flotilla] 2026-01-01T12:00:01+02:00 starting",
				"b 10:00:01 b1", "a 10:00:00 a1", "b 10:00:03 b2", "a 10:00:02 a2"},
			[]string{"a [flotilla] 2026-01-01T12:00:00+02:00 starting", "a 10:00:00 a1",
				"b [flotilla] 2026-01-01T12:00:01+02:00 starting", "b 10:00:01 b1", "a 10:00:02 a2", "b 10:00:03 b2"},
		},
		"over midnight": {
			[]string{"a 23:59:59 a1", "b 00:00:01 b1", "a 00:00:02 a2", "b 00:00:03 b2"},
			[]string{"a 23:59:59 a1", "b 00:00:01 b1", "a 00:00:02 a2", "b 00:00:03 b2"},
		},
		"one instance keeps its own order": {
			[]string{"a 10:00:05 late", "a 10:00:01 early", "b 10:00:03 b"},
			[]string{"b 10:00:03 b", "a 10:00:05 late", "a 10:00:01 early"},
		},
		"without times the blocks stay whole": {
			[]string{"a one", "b 10:00:00 b1", "a two", "b 10:00:01 b2"},
			[]string{"a one", "a two", "b 10:00:00 b1", "b 10:00:01 b2"},
		},
	} {
		if got := order(tc.in...); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
}
