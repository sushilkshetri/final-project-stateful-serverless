package owner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"final-project-stateful-serverless/shared"
)

// route says which object kind and operation one public route runs.
type route struct {
	kind, op string
}

// routes maps the routes both sides share (shared/api.go) to the object
// operation each one runs. For example POST /events/concert1/book runs "book"
// on the object event/concert1.
var routes = map[string]route{
	shared.RouteBook:       {"event", "book"},
	shared.RouteReset:      {"event", "reset"},
	shared.RouteGetEvent:   {"event", "get"},
	shared.RouteAdd:        {"counter", "add"},
	shared.RouteGetCounter: {"counter", "get"},
}

// NewServer returns the owner node's HTTP API: the routes both sides share,
// plus the health check.
func NewServer(host *Host) http.Handler {
	mux := http.NewServeMux()
	for path, rt := range routes {
		mux.HandleFunc(path, handle(host, rt))
	}
	mux.HandleFunc(shared.RouteHealth, health(host))
	return mux
}

// health answers the load balancer's health check with the number of objects
// that are awake.
func health(host *Host) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		shared.WriteJSON(w, http.StatusOK, map[string]int{"activeObjects": host.Active()})
	}
}

// handle returns the handler that runs rt on the object named in the path,
// writes the per-request log line and answers with the result.
func handle(host *Host, rt route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start, id := time.Now(), r.PathValue("id")
		result, stats, err := runRoute(host, r, rt, id)
		logCall(r.Header.Get(shared.TestHeader), rt, id, start, result, stats, err)
		if err != nil {
			shared.WriteJSON(w, statusFor(err), map[string]string{"error": err.Error()})
			return
		}
		shared.WriteJSON(w, http.StatusOK, result)
	}
}

// runRoute checks the id, reads the body and passes the operation to the
// host.
func runRoute(host *Host, r *http.Request, rt route, id string) (any, Stats, error) {
	if !shared.ValidID(id) {
		return nil, Stats{}, fmt.Errorf("%w: invalid id %q", ErrBadArgs, id)
	}
	args, err := io.ReadAll(io.LimitReader(r.Body, shared.MaxBodyBytes))
	if err != nil {
		return nil, Stats{}, fmt.Errorf("%w: %v", ErrBadArgs, err)
	}
	return host.Call(r.Context(), rt.kind, id, rt.op, args)
}

// logLine is the stateful side's per-request log line: the shared fields plus
// how long the request waited in the object's mailbox, how many requests were
// handled in its batch, and how long that batch took to save.
type logLine struct {
	shared.LogLine
	QueueWaitMS float64 `json:"queue_wait_ms"`
	BatchSize   int     `json:"batch_size"`
	SaveMS      float64 `json:"save_ms"`
}

// logCall writes the per-request log line for one operation.
func logCall(test string, rt route, id string, start time.Time, result any, st Stats, err error) {
	shared.Log(logLine{
		LogLine:     shared.NewLogLine("stateful", test, rt.kind+"/"+id, rt.op, start, result, err),
		QueueWaitMS: shared.MS(st.QueueWait),
		BatchSize:   st.BatchSize,
		SaveMS:      shared.MS(st.SaveTime),
	})
}

// statusFor maps an error to an HTTP status code. 400 means the request was
// wrong; 503 means nothing was applied and the caller may try again.
func statusFor(err error) int {
	switch {
	case errors.Is(err, ErrUnknownKind),
		errors.Is(err, ErrUnknownOp),
		errors.Is(err, ErrBadArgs):
		return http.StatusBadRequest
	case errors.Is(err, ErrNotSaved),
		errors.Is(err, ErrUnavailable),
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
