package shared

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"
)

// TestHeader carries the name of the test run, for example
// "stateless-booking-high-u10-r1", from the load generator to the log lines.
const TestHeader = "X-Test"

// LogLine holds the fields every per-request log line has, on both sides.
// Each side embeds it in its own line type and adds its own fields.
type LogLine struct {
	TS        string  `json:"ts"`              // when the request finished, UTC
	Side      string  `json:"side"`            // "stateful" or "stateless"
	Test      string  `json:"test"`            // the test run, from TestHeader
	ObjectID  string  `json:"object_id"`       // for example "event/concert1"
	Op        string  `json:"op"`              // for example "book"
	Result    string  `json:"result"`          // for example "booked", "sold_out", "ok" or "error"
	LatencyMS float64 `json:"latency_ms"`      // time this side spent on the request
	Error     string  `json:"error,omitempty"` // what went wrong, if the request failed
}

// NewLogLine fills in the common fields for a request that started at start
// and has just finished with result or err.
func NewLogLine(side, test, objectID, op string, start time.Time, result any, err error) LogLine {
	line := LogLine{
		TS:        time.Now().UTC().Format(time.RFC3339Nano),
		Side:      side,
		Test:      test,
		ObjectID:  objectID,
		Op:        op,
		Result:    "ok",
		LatencyMS: MS(time.Since(start)),
	}
	if err != nil {
		line.Result, line.Error = "error", err.Error()
	} else if s, ok := result.(interface{ Summary() string }); ok {
		line.Result = s.Summary()
	}
	return line
}

// logMu keeps log lines from different goroutines from mixing.
var logMu sync.Mutex

// Log writes line as one JSON line on stdout. On AWS, stdout goes to
// CloudWatch Logs.
func Log(line any) {
	data, err := json.Marshal(line)
	if err != nil {
		log.Printf("log line could not be encoded: %v", err)
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	_, _ = os.Stdout.Write(append(data, '\n'))
}

// MS converts a duration to milliseconds, keeping microsecond precision.
func MS(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}
