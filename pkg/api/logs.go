package api

// LogEvent says what happened to an instance in a merged log stream.
type LogEvent string

// Events of a merged log stream. Consumers should ignore ones they do not
// know, so that more can be added.
const (
	LogStart LogEvent = "start" // the lines of this instance follow
	// LogEnd says that the instance finished or was removed (see Message) and
	// has no more lines. Without a pod it is the last entry of a stream that
	// is complete: one that stops without it was cut off and is worth reopening.
	LogEnd   LogEvent = "end"
	LogError LogEvent = "error" // its log cannot be read right now (see Message)
	LogPing  LogEvent = "ping"  // keep-alive; concerns no instance
)

// LogDeleted is the message of the LogEnd event of an instance that was
// removed. For one that finished, the message is its phase.
const LogDeleted = "Deleted"

// LogEntry is one element of the merged log of a workload:
// GET /api/v1/{deployments|daemonsets|jobs}/{name}/log?format=json answers
// with one of them per line. It is either a line of output or an event.
type LogEntry struct {
	Pod string `json:"pod,omitempty"`
	// Line is one whole line without its line break. It is nil for events;
	// an empty line of output is an empty string.
	Line    *string  `json:"line,omitempty"`
	Event   LogEvent `json:"event,omitempty"`
	Message string   `json:"message,omitempty"`
}
