package db

import (
	"context"
	"errors"

	"final-project-stateful-serverless/shared"
)

// Stats describes the work one booking took. It goes into the per-request
// log line.
type Stats struct {
	Retries         int // extra read-check-write rounds after the first
	ConditionFailed int // writes rejected because another request wrote first
}

// LoadEvent returns the latest saved copy of an event, or a new full event if
// it has never been saved.
func LoadEvent(ctx context.Context, t Table, id string) (Event, error) {
	ev, found, err := t.GetEvent(ctx, id)
	if err != nil {
		return Event{}, err
	}
	if !found {
		return NewEvent(), nil
	}
	return ev, nil
}

// Book books one seat on an event for one user, the stateless way:
//
//  1. read the latest copy of the event from the table
//  2. check the shared booking rules against it
//  3. write the change back, but only if nobody changed the event since step 1
//  4. if somebody did, the write is rejected: wait a moment and start again
//
// Many copies of Book run at once for the same event, one per request, and
// none of them knows about the others. The version check in step 3 is the
// only thing that stops them from selling a seat twice.
func Book(ctx context.Context, t Table, p Policy, eventID, userID string) (shared.BookResult, Stats, error) {
	var st Stats
	for attempt := 1; ; attempt++ {
		// 1. Read the latest copy.
		ev, err := LoadEvent(ctx, t, eventID)
		if err != nil {
			return shared.BookResult{}, st, err
		}

		// 2. Check the rules. If the answer is no, there is nothing to write.
		outcome := shared.CanBook(ev.SeatsLeft, ev.Tickets[userID])
		if outcome != shared.Booked {
			return shared.BookResult{Outcome: outcome, SeatsLeft: ev.SeatsLeft}, st, nil
		}

		// 3. Write the change, only if the event is still the version we read.
		next := ev.clone()
		next.SeatsLeft--
		next.Tickets[userID]++
		next.Version++

		err = t.PutEventIf(ctx, eventID, next, ev.Version)
		if err == nil {
			return shared.BookResult{Outcome: shared.Booked, SeatsLeft: next.SeatsLeft}, st, nil
		}
		if !errors.Is(err, ErrConflict) {
			return shared.BookResult{}, st, err
		}

		// 4. Another booking wrote first, so this write was thrown away.
		st.ConditionFailed++
		if attempt >= p.MaxAttempts {
			return shared.BookResult{}, st, ErrTooManyRetries
		}
		if err := p.Wait(ctx, attempt); err != nil {
			return shared.BookResult{}, st, err
		}
		st.Retries++
	}
}
