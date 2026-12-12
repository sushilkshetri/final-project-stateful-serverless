// Package shared holds everything both sides must do the same way: the
// booking rules, the JSON shapes, the per-request log line, the HTTP routes
// and the AWS client settings. Keeping them in one place means the only
// difference between the two sides is where the state lives.
//
// Each side's Docker image compiles its own copy of this package, so sharing
// it needs nothing extra on AWS.
package shared

import "regexp"

// Booking rules.
const (
	// DefaultSeats is how many seats a new or reset event has.
	DefaultSeats = 100

	// MaxTicketsPerUser is the most tickets one user may hold for one event.
	MaxTicketsPerUser = 2
)

// Outcome is the result of one booking attempt.
type Outcome string

// The possible outcomes of a booking attempt.
const (
	Booked       Outcome = "booked"
	SoldOut      Outcome = "sold_out"
	LimitReached Outcome = "limit_reached"
)

// CanBook decides whether a user may book one more seat. seatsLeft is how
// many seats the event has left and held is how many tickets the user
// already has. It only decides; it never changes anything.
func CanBook(seatsLeft, held int) Outcome {
	switch {
	case seatsLeft <= 0:
		return SoldOut
	case held >= MaxTicketsPerUser:
		return LimitReached
	default:
		return Booked
	}
}

// Summarize builds the public view of an event: its seat counts, the tickets
// sold in total and the most tickets any one user holds. The checks after a
// test run use it to prove nothing was oversold.
func Summarize(seats, seatsLeft int, tickets map[string]int) EventInfo {
	info := EventInfo{Seats: seats, SeatsLeft: seatsLeft}
	for _, n := range tickets {
		info.Sold += n
		info.MaxPerUser = max(info.MaxPerUser, n)
	}
	return info
}

// validID matches the ids both sides accept.
var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ValidID reports whether id is 1 to 128 letters, digits, "_" or "-". Both
// sides refuse every other id, so ids are always safe in URLs, DynamoDB keys
// and file names.
func ValidID(id string) bool {
	return validID.MatchString(id)
}
