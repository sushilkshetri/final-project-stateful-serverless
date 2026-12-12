// Package db is the stateless side's storage. The service keeps nothing
// between requests, so every request reads the latest state from the table
// and writes its change back. Many requests for the same event can run at
// once, so every booking write checks that nobody else wrote in between.
package db

import (
	"context"
	"errors"
	"maps"

	"final-project-stateful-serverless/shared"
)

// Table is the storage the stateless side reads and writes. DynamoTable is
// the real one on AWS; MemoryTable is for tests and local runs.
type Table interface {
	// GetEvent reads the latest saved copy of an event. found is false if
	// the event has never been saved.
	GetEvent(ctx context.Context, id string) (ev Event, found bool, err error)

	// PutEventIf saves ev, but only if the stored event still has version
	// expected. expected 0 means "only if it has never been saved". If
	// another request changed the event first, nothing is saved and
	// PutEventIf returns ErrConflict.
	PutEventIf(ctx context.Context, id string, ev Event, expected int64) error

	// ResetEvent puts an event back to a full house with no tickets and
	// moves its version up by one, before a test run.
	ResetEvent(ctx context.Context, id string) error

	// AddCounter adds 1 to a counter in one atomic step and returns the new
	// value. A counter that doesn't exist yet starts at 0.
	AddCounter(ctx context.Context, id string) (int64, error)

	// GetCounter reads a counter's value. A counter that doesn't exist yet
	// reads as 0.
	GetCounter(ctx context.Context, id string) (int64, error)
}

// Event is one concert as stored in the table: the same fields as the
// stateful side's event, plus Version.
type Event struct {
	Seats     int            `dynamodbav:"seats"`     // total seats
	SeatsLeft int            `dynamodbav:"seatsLeft"` // seats not booked yet
	Tickets   map[string]int `dynamodbav:"tickets"`   // userID -> tickets held

	// Version goes up by one with every saved change; 0 means the event has
	// never been saved. A write only succeeds if the version is still the
	// one the writer read. That check is what stops two bookings from
	// overwriting each other.
	Version int64 `dynamodbav:"version"`
}

// NewEvent returns an event that has never been saved, with every seat free.
func NewEvent() Event {
	return Event{
		Seats:     shared.DefaultSeats,
		SeatsLeft: shared.DefaultSeats,
		Tickets:   make(map[string]int),
	}
}

// Info returns the public view of the event.
func (e Event) Info() shared.EventInfo {
	return shared.Summarize(e.Seats, e.SeatsLeft, e.Tickets)
}

// clone returns a copy of e that shares no memory with it, so changing the
// copy never changes the original.
func (e Event) clone() Event {
	c := e
	c.Tickets = maps.Clone(e.Tickets)
	if c.Tickets == nil {
		c.Tickets = make(map[string]int)
	}
	return c
}

var (
	// ErrConflict means another request changed the event after it was
	// read, so the write was rejected. DynamoDB still bills a rejected write.
	ErrConflict = errors.New("event changed by another request")

	// ErrTooManyRetries means a booking lost the race on every attempt and
	// gave up. Nothing was saved, so the caller may safely try again.
	ErrTooManyRetries = errors.New("too many conflicting bookings, try again")
)
