package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"final-project-stateful-serverless/shared"
	"final-project-stateful-serverless/stateless/db"
)

// newTestServer runs the API over an empty in-memory table.
func newTestServer(t *testing.T) *httptest.Server {
	a := &API{Table: db.NewMemoryTable(0), Retry: db.DefaultPolicy}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return srv
}

// send makes one request, decodes the JSON answer into out (if not nil) and
// returns the status code.
func send(t *testing.T, srv *httptest.Server, method, path, body string, out any) int {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode
}

// TestBookStatusCodes checks the status code for good and bad booking
// requests.
func TestBookStatusCodes(t *testing.T) {
	srv := newTestServer(t)
	tests := []struct {
		name string
		path string
		body string
		want int
	}{
		{"valid booking", "/events/concert1/book", `{"userId":"ram"}`, http.StatusOK},
		{"missing user", "/events/concert1/book", `{}`, http.StatusBadRequest},
		{"empty body", "/events/concert1/book", ``, http.StatusBadRequest},
		{"broken JSON", "/events/concert1/book", `{"userId":`, http.StatusBadRequest},
		{"unsafe event id", "/events/a.b/book", `{"userId":"ram"}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := send(t, srv, http.MethodPost, tt.path, tt.body, nil); got != tt.want {
				t.Fatalf("status %d, want %d", got, tt.want)
			}
		})
	}
}

// TestBookThenGet checks that a booking shows up when the event is read.
func TestBookThenGet(t *testing.T) {
	srv := newTestServer(t)

	var booked shared.BookResult
	send(t, srv, http.MethodPost, "/events/concert1/book", `{"userId":"ram"}`, &booked)
	if booked.Outcome != shared.Booked || booked.SeatsLeft != 99 {
		t.Fatalf("book got %+v, want booked with 99 left", booked)
	}

	var info shared.EventInfo
	send(t, srv, http.MethodGet, "/events/concert1", "", &info)
	if want := (shared.EventInfo{Seats: 100, SeatsLeft: 99, Sold: 1, MaxPerUser: 1}); info != want {
		t.Fatalf("get got %+v, want %+v", info, want)
	}
}

// TestResetThenGet checks that a reset gives the event a full house again.
func TestResetThenGet(t *testing.T) {
	srv := newTestServer(t)
	send(t, srv, http.MethodPost, "/events/concert1/book", `{"userId":"ram"}`, nil)

	if got := send(t, srv, http.MethodPost, "/events/concert1/reset", "", nil); got != http.StatusOK {
		t.Fatalf("reset status %d", got)
	}
	var info shared.EventInfo
	send(t, srv, http.MethodGet, "/events/concert1", "", &info)
	if want := (shared.EventInfo{Seats: 100, SeatsLeft: 100}); info != want {
		t.Fatalf("got %+v, want %+v", info, want)
	}
}

// TestCounterAdd checks that each add adds 1.
func TestCounterAdd(t *testing.T) {
	srv := newTestServer(t)
	send(t, srv, http.MethodPost, "/counters/c1/add", "", nil)
	send(t, srv, http.MethodPost, "/counters/c1/add", "", nil)

	var res shared.CounterResult
	send(t, srv, http.MethodGet, "/counters/c1", "", &res)
	if res.Value != 2 {
		t.Fatalf("got %d, want 2", res.Value)
	}
}

// TestHealth checks the load balancer's health check.
func TestHealth(t *testing.T) {
	srv := newTestServer(t)
	if got := send(t, srv, http.MethodGet, "/healthz", "", nil); got != http.StatusOK {
		t.Fatalf("status %d, want 200", got)
	}
}

// TestErrorStatus checks the status code for each kind of error.
func TestErrorStatus(t *testing.T) {
	for err, want := range map[error]int{
		errBadRequest:            http.StatusBadRequest,
		db.ErrTooManyRetries:     http.StatusServiceUnavailable,
		context.DeadlineExceeded: http.StatusServiceUnavailable,
		db.ErrConflict:           http.StatusInternalServerError,
	} {
		if got := statusFor(err); got != want {
			t.Errorf("statusFor(%v) = %d, want %d", err, got, want)
		}
	}
}
