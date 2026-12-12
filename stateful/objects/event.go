package objects

import (
	"encoding/json"
	"fmt"

	"final-project-stateful-serverless/shared"
	"final-project-stateful-serverless/stateful/owner"
)

// Event is one concert with a fixed number of seats (test 2). It uses the
// shared booking rules: never sell more seats than exist, and at most
// shared.MaxTicketsPerUser tickets per user.
type Event struct {
	Seats     int            `json:"seats"`     // total seats
	SeatsLeft int            `json:"seatsLeft"` // seats not booked yet
	Tickets   map[string]int `json:"tickets"`   // userID -> tickets held
}

// Event must satisfy owner.Object.
var _ owner.Object = (*Event)(nil)

// NewEvent creates an event with shared.DefaultSeats free seats.
func NewEvent() *Event {
	return &Event{
		Seats:     shared.DefaultSeats,
		SeatsLeft: shared.DefaultSeats,
		Tickets:   make(map[string]int),
	}
}

// Apply runs one of three operations:
//
//	book    {"userId": "ram"}   books one seat if the rules allow it
//	get                         returns the seat counts
//	reset                       starts the event over (before each test run)
func (e *Event) Apply(op string, args []byte) (any, bool, error) {
	switch op {
	case "book":
		return e.book(args)
	case "get":
		return shared.Summarize(e.Seats, e.SeatsLeft, e.Tickets), false, nil
	case "reset":
		*e = *NewEvent()
		return shared.Summarize(e.Seats, e.SeatsLeft, e.Tickets), true, nil
	default:
		return nil, false, fmt.Errorf("%w: an event has no %q", owner.ErrUnknownOp, op)
	}
}

// book checks the booking rules for one user and books one seat if they
// allow it.
func (e *Event) book(args []byte) (any, bool, error) {
	var a shared.BookArgs
	if err := json.Unmarshal(args, &a); err != nil || a.UserID == "" {
		return nil, false, fmt.Errorf(`%w: body must be {"userId": "..."}`, owner.ErrBadArgs)
	}

	outcome := shared.CanBook(e.SeatsLeft, e.Tickets[a.UserID])
	if outcome != shared.Booked {
		return shared.BookResult{Outcome: outcome, SeatsLeft: e.SeatsLeft}, false, nil
	}

	e.SeatsLeft--
	e.Tickets[a.UserID]++
	return shared.BookResult{Outcome: shared.Booked, SeatsLeft: e.SeatsLeft}, true, nil
}

// Snapshot returns the event as JSON for saving.
func (e *Event) Snapshot() ([]byte, error) {
	return json.Marshal(e)
}

// Restore loads an event saved by Snapshot.
func (e *Event) Restore(data []byte) error {
	saved := NewEvent()
	if err := json.Unmarshal(data, saved); err != nil {
		return err
	}
	if saved.Tickets == nil {
		saved.Tickets = make(map[string]int)
	}
	*e = *saved
	return nil
}
