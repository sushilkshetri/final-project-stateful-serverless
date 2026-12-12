package objects

import (
	"encoding/json"
	"fmt"

	"final-project-stateful-serverless/shared"
	"final-project-stateful-serverless/stateful/owner"
)

// Counter is a number that callers add 1 to (tests 1 and 3).
type Counter struct {
	Value int64 `json:"value"`
}

// Counter must satisfy owner.Object.
var _ owner.Object = (*Counter)(nil)

// NewCounter creates a counter that starts at 0.
func NewCounter() *Counter {
	return &Counter{}
}

// Apply runs "add" (adds 1 and returns the new value) or "get" (returns the
// value).
func (c *Counter) Apply(op string, _ []byte) (any, bool, error) {
	switch op {
	case "add":
		c.Value++
		return shared.CounterResult{Value: c.Value}, true, nil
	case "get":
		return shared.CounterResult{Value: c.Value}, false, nil
	default:
		return nil, false, fmt.Errorf("%w: a counter has no %q", owner.ErrUnknownOp, op)
	}
}

// Snapshot returns the counter as JSON for saving.
func (c *Counter) Snapshot() ([]byte, error) {
	return json.Marshal(c)
}

// Restore loads a counter saved by Snapshot.
func (c *Counter) Restore(data []byte) error {
	return json.Unmarshal(data, c)
}
