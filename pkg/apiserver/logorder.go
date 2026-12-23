package apiserver

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

// inTimeOrder sorts the history at the beginning of a merged log by the times
// that most programs print in front of their lines. Without it every instance
// would come as one block, and a request that went through three of them could
// not be followed.
//
// This is best effort. The lines of one instance always keep their order, and
// lines without a time (stack traces) stay with the line before them. If the
// instances print no comparable times, their blocks stay whole. Where the times
// do not decide, the order of pods does, and not who was the first to answer.
func inTimeOrder(past []api.LogEntry, pods []string) []api.LogEntry {
	var streams []*logStream
	byPod := map[string]*logStream{}
	stream := func(pod string) *logStream {
		st := byPod[pod]
		if st == nil {
			st = &logStream{}
			byPod[pod] = st
			streams = append(streams, st)
		}
		return st
	}
	for _, pod := range pods {
		stream(pod)
	}
	for _, e := range past {
		stream(e.Pod).add(e)
	}
	streams = slices.DeleteFunc(streams, func(st *logStream) bool { return len(st.entries) == 0 })
	if len(streams) < 2 {
		return past
	}

	// Times with a date and times without one cannot be compared, so the kind
	// that is printed more often has to be known for every instance.
	dated, clock := 0, 0
	for _, st := range streams {
		dated += st.dated
		clock += st.clock
	}
	kind := stampDated
	if clock > dated {
		kind = stampClock
	}
	sortable := true
	for _, st := range streams {
		sortable = st.fillKeys(kind) && sortable
	}

	out := make([]api.LogEntry, 0, len(past))
	if !sortable {
		for _, st := range streams {
			out = append(out, st.entries...)
		}
		return out
	}
	var last *logStream
	for len(out) < len(past) {
		var next *logStream
		for _, st := range streams {
			if st.pos == len(st.entries) {
				continue
			}
			// With equal times, stay with the same instance.
			if next == nil || st.key() < next.key() || (st.key() == next.key() && st == last) {
				next = st
			}
		}
		out = append(out, next.entries[next.pos])
		next.pos++
		last = next
	}
	return out
}

// logStream is the history of one instance.
type logStream struct {
	entries []api.LogEntry
	stamps  []stamp
	keys    []int64 // sortable time of every entry
	dated   int     // how many stamps of each kind there are
	clock   int
	pos     int
}

func (st *logStream) add(e api.LogEntry) {
	var s stamp
	if e.Line != nil {
		s = findStamp(*e.Line)
	}
	st.entries = append(st.entries, e)
	st.stamps = append(st.stamps, s)
	// The agent's own lines always have a date, whatever the program prints.
	if e.Line != nil && !strings.HasPrefix(*e.Line, "[flotilla]") {
		switch s.kind {
		case stampDated:
			st.dated++
		case stampClock:
			st.clock++
		}
	}
}

func (st *logStream) key() int64 { return st.keys[st.pos] }

// fillKeys gives every entry the time of its own stamp or of the last stamp
// before it. It returns false if there is no stamp of that kind.
func (st *logStream) fillKeys(kind stampKind) bool {
	const day = int64(24 * time.Hour)
	st.keys = make([]int64, len(st.entries))
	known, shift, later := make([]bool, len(st.entries)), int64(0), int64(0)
	found := false
	for i := len(st.stamps) - 1; i >= 0; i-- {
		if st.stamps[i].kind != kind {
			continue
		}
		key := st.stamps[i].ns + shift
		if kind == stampClock && found && key > later+day/2 {
			key -= day // before midnight; all logs end today, so count back from there
			shift -= day
		}
		st.keys[i], known[i], later, found = key, true, key, true
	}
	if !found {
		return false
	}
	prev := later // entries before the first stamp belong to the first stamp
	for i := range st.keys {
		if known[i] {
			prev = st.keys[i]
		}
		st.keys[i] = prev
	}
	return true
}

type stampKind int

const (
	stampNone stampKind = iota
	stampDated
	stampClock // only a time of day
)

// stamp is the time a program printed in a line: nanoseconds since 1970, or
// since midnight for a time of day.
type stamp struct {
	kind stampKind
	ns   int64
}

var (
	colorCodes = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// 2026-12-23T10:11:12.123Z, 2026-12-23 10:11:12,123, 2026/12/23 10:11:12
	// or 10:11:12.123
	timeText = regexp.MustCompile(`(?:(\d{4})[-/](\d{2})[-/](\d{2})[T ])?(\d{2}):(\d{2}):(\d{2})(?:[.,](\d{1,9}))?(Z|[+-]\d{2}:?\d{2})?`)
	// {"time":1766484672123} or {"ts":1766484672.123}
	timeNumber = regexp.MustCompile(`"(?:time|ts|timestamp)"\s*:\s*(?:(\d{13})|(\d{10})(?:\.(\d{1,9}))?)\b`)
)

// findStamp looks for a time at the beginning of a line, or anywhere near it
// in a JSON object. Further to the right it would be part of the message.
func findStamp(line string) stamp {
	const text, object = 48, 1024
	if len(line) > object {
		line = line[:object]
	}
	line = colorCodes.ReplaceAllString(line, "")
	limit := text
	if strings.HasPrefix(line, "{") {
		limit = object
		if m := timeNumber.FindStringSubmatch(line); m != nil {
			if m[1] != "" {
				return stamp{stampDated, number(m[1]) * int64(time.Millisecond)}
			}
			return stamp{stampDated, number(m[2])*int64(time.Second) + fraction(m[3])}
		}
	}
	at := timeText.FindStringSubmatchIndex(line)
	if at == nil || at[0] > limit {
		return stamp{}
	}
	group := func(i int) string {
		if at[2*i] < 0 {
			return ""
		}
		return line[at[2*i]:at[2*i+1]]
	}
	hour, minute, sec, nano := number(group(4)), number(group(5)), number(group(6)), fraction(group(7))
	if hour > 23 || minute > 59 || sec > 60 {
		return stamp{}
	}
	if group(1) == "" {
		return stamp{stampClock, (hour*3600+minute*60+sec)*int64(time.Second) + nano}
	}
	// Programs that print no time zone usually mean the local one.
	zone := time.Local
	if z := strings.Replace(group(8), ":", "", 1); z == "Z" {
		zone = time.UTC
	} else if z != "" {
		offset := int(number(z[1:3])*3600 + number(z[3:5])*60)
		if z[0] == '-' {
			offset = -offset
		}
		zone = time.FixedZone("", offset)
	}
	t := time.Date(int(number(group(1))), time.Month(number(group(2))), int(number(group(3))),
		int(hour), int(minute), int(sec), int(nano), zone)
	return stamp{stampDated, t.UnixNano()}
}

func number(digits string) int64 {
	n, _ := strconv.ParseInt(digits, 10, 64)
	return n
}

// fraction converts the digits after a decimal point to nanoseconds.
func fraction(digits string) int64 {
	return number((digits + "000000000")[:9])
}
