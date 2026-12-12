// Package api is the stateless side's HTTP API. Every request reads and
// writes the table directly and nothing is kept between requests, so any
// number of copies of the service could run it at once.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"final-project-stateful-serverless/shared"
	"final-project-stateful-serverless/stateless/db"
)

// API runs the stateless operations against one table.
type API struct {
	Table db.Table  // where events and counters are stored
	Retry db.Policy // how a booking retries after losing a race
}

// Handler returns the HTTP routes: the same ones the stateful side serves,
// plus the health check.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(shared.RouteBook, a.book)
	mux.HandleFunc(shared.RouteReset, a.reset)
	mux.HandleFunc(shared.RouteGetEvent, a.getEvent)
	mux.HandleFunc(shared.RouteAdd, a.add)
	mux.HandleFunc(shared.RouteGetCounter, a.getCounter)
	mux.HandleFunc(shared.RouteHealth, health)
	return mux
}

// errBadRequest marks errors caused by the request, not by the system.
var errBadRequest = errors.New("bad request")

// book books one seat with the read-check-write loop in db.Book.
func (a *API) book(w http.ResponseWriter, r *http.Request) {
	start, id := time.Now(), r.PathValue("id")
	var result shared.BookResult
	var stats db.Stats
	userID, err := readBooking(r, id)
	if err == nil {
		result, stats, err = db.Book(r.Context(), a.Table, a.Retry, id, userID)
	}
	finish(w, r, start, "event", "book", result, stats, err)
}

// reset puts an event back to a full house before a test run.
func (a *API) reset(w http.ResponseWriter, r *http.Request) {
	start, id := time.Now(), r.PathValue("id")
	err := checkID(id)
	if err == nil {
		err = a.Table.ResetEvent(r.Context(), id)
	}
	result := shared.EventInfo{Seats: shared.DefaultSeats, SeatsLeft: shared.DefaultSeats}
	finish(w, r, start, "event", "reset", result, db.Stats{}, err)
}

// getEvent returns an event's seat counts. A new event shows a full house.
func (a *API) getEvent(w http.ResponseWriter, r *http.Request) {
	start, id := time.Now(), r.PathValue("id")
	var result shared.EventInfo
	err := checkID(id)
	if err == nil {
		var ev db.Event
		ev, err = db.LoadEvent(r.Context(), a.Table, id)
		result = ev.Info()
	}
	finish(w, r, start, "event", "get", result, db.Stats{}, err)
}

// add adds 1 to a counter with one atomic update, so it never retries.
func (a *API) add(w http.ResponseWriter, r *http.Request) {
	start, id := time.Now(), r.PathValue("id")
	var result shared.CounterResult
	err := checkID(id)
	if err == nil {
		result.Value, err = a.Table.AddCounter(r.Context(), id)
	}
	finish(w, r, start, "counter", "add", result, db.Stats{}, err)
}

// getCounter returns a counter's value.
func (a *API) getCounter(w http.ResponseWriter, r *http.Request) {
	start, id := time.Now(), r.PathValue("id")
	var result shared.CounterResult
	err := checkID(id)
	if err == nil {
		result.Value, err = a.Table.GetCounter(r.Context(), id)
	}
	finish(w, r, start, "counter", "get", result, db.Stats{}, err)
}

// health answers the load balancer's health check.
func health(w http.ResponseWriter, _ *http.Request) {
	shared.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// checkID refuses ids that are not safe to use as keys.
func checkID(id string) error {
	if !shared.ValidID(id) {
		return fmt.Errorf("%w: invalid id %q", errBadRequest, id)
	}
	return nil
}

// readBooking checks the event id and reads the user from the body
// {"userId": "..."}.
func readBooking(r *http.Request, id string) (string, error) {
	if err := checkID(id); err != nil {
		return "", err
	}
	var args shared.BookArgs
	body, err := io.ReadAll(io.LimitReader(r.Body, shared.MaxBodyBytes))
	if err == nil {
		err = json.Unmarshal(body, &args)
	}
	if err != nil || args.UserID == "" {
		return "", fmt.Errorf(`%w: body must be {"userId": "..."}`, errBadRequest)
	}
	return args.UserID, nil
}

// logLine is the stateless side's per-request log line: the shared fields
// plus how many times a booking started over and how many of its writes
// DynamoDB rejected.
type logLine struct {
	shared.LogLine
	Retries         int `json:"retries"`
	ConditionFailed int `json:"condition_failed"`
}

// finish writes the per-request log line and sends the answer.
func finish(w http.ResponseWriter, r *http.Request, start time.Time, kind, op string, result any, st db.Stats, err error) {
	shared.Log(logLine{
		LogLine:         shared.NewLogLine("stateless", r.Header.Get(shared.TestHeader), kind+"/"+r.PathValue("id"), op, start, result, err),
		Retries:         st.Retries,
		ConditionFailed: st.ConditionFailed,
	})
	if err != nil {
		shared.WriteJSON(w, statusFor(err), map[string]string{"error": err.Error()})
		return
	}
	shared.WriteJSON(w, http.StatusOK, result)
}

// statusFor maps an error to an HTTP status code. 400 means the request was
// wrong. 503 means nothing was saved and the caller may try again.
func statusFor(err error) int {
	switch {
	case errors.Is(err, errBadRequest):
		return http.StatusBadRequest
	case errors.Is(err, db.ErrTooManyRetries),
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
