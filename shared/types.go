package shared

// BookArgs is the body of a booking request: {"userId": "ram"}.
type BookArgs struct {
	UserID string `json:"userId"`
}

// BookResult is the answer to a booking request.
type BookResult struct {
	Outcome   Outcome `json:"outcome"`
	SeatsLeft int     `json:"seatsLeft"`
}

// Summary returns the outcome as one word for the per-request log line.
func (r BookResult) Summary() string {
	return string(r.Outcome)
}

// EventInfo is the answer to reading or resetting an event.
type EventInfo struct {
	Seats      int `json:"seats"`      // total seats
	SeatsLeft  int `json:"seatsLeft"`  // seats not booked yet
	Sold       int `json:"sold"`       // tickets held by all users together
	MaxPerUser int `json:"maxPerUser"` // most tickets held by any one user
}

// CounterResult is the answer to a counter request.
type CounterResult struct {
	Value int64 `json:"value"`
}
