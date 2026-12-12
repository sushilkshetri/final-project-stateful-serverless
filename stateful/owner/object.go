// Package owner runs single-owner objects. Every object has exactly one
// goroutine, its owner, that handles the object's requests one at a time and
// saves the object's state before answering anyone.
package owner

import "errors"

// Object is one piece of shared state, such as one event or one counter.
//
// The owner calls these methods from a single goroutine, so an Object never
// needs locks. Apply must not do any I/O; the owner saves after each batch.
type Object interface {
	// Apply runs one operation against the in-memory state. args is the
	// request's JSON body (it may be empty). Apply returns the answer for
	// the caller and whether the saved state changed. If it returns an
	// error, it must not have changed the state.
	Apply(op string, args []byte) (result any, changed bool, err error)

	// Snapshot returns the current state as a JSON object, for saving.
	Snapshot() ([]byte, error)

	// Restore replaces the state with one saved earlier by Snapshot.
	Restore(data []byte) error
}

// Factory creates the object with the given id in its starting state, for
// example an event with 100 seats. The owner then loads its saved state, if
// there is any.
type Factory func(id string) Object

var (
	// ErrUnknownKind means no Factory is registered for the object kind.
	ErrUnknownKind = errors.New("unknown object kind")

	// ErrUnknownOp means the object does not support the operation.
	ErrUnknownOp = errors.New("unknown operation")

	// ErrBadArgs means the operation's arguments could not be used.
	ErrBadArgs = errors.New("bad arguments")

	// ErrNotSaved means the change could not be saved, so it was thrown
	// away. Nothing was applied, so the caller may safely retry.
	ErrNotSaved = errors.New("change could not be saved")

	// ErrUnavailable means the object could not be loaded or kept running.
	ErrUnavailable = errors.New("object unavailable, try again")

	// errStopped means the owner stopped before handling the request, so
	// the request was never applied. Host.Call retries on a fresh owner.
	errStopped = errors.New("owner stopped")
)
