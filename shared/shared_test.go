package shared

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCanBook checks every booking outcome, including that sold out wins over
// the ticket limit.
func TestCanBook(t *testing.T) {
	tests := []struct {
		name      string
		seatsLeft int
		held      int
		want      Outcome
	}{
		{"seat available, no tickets yet", 10, 0, Booked},
		{"seat available, one ticket", 10, 1, Booked},
		{"user at the limit", 10, MaxTicketsPerUser, LimitReached},
		{"no seats left", 0, 0, SoldOut},
		{"sold out wins over the limit", 0, MaxTicketsPerUser, SoldOut},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanBook(tt.seatsLeft, tt.held); got != tt.want {
				t.Errorf("CanBook(%d, %d) = %q, want %q", tt.seatsLeft, tt.held, got, tt.want)
			}
		})
	}
}

// TestSummarize checks the tickets sold in total and the most held by one
// user.
func TestSummarize(t *testing.T) {
	got := Summarize(100, 97, map[string]int{"ram": 2, "sita": 1})
	want := EventInfo{Seats: 100, SeatsLeft: 97, Sold: 3, MaxPerUser: 2}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// TestValidID checks which ids are accepted.
func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{
		"concert1":               true,
		"run-1_e0":               true,
		strings.Repeat("a", 128): true,
		strings.Repeat("a", 129): false,
		"":                       false,
		"a.b":                    false,
		"../x":                   false,
		"a b":                    false,
	} {
		if got := ValidID(id); got != want {
			t.Errorf("ValidID(%q) = %v, want %v", id, got, want)
		}
	}
}

// TestWriteJSON checks the status code, the content type and the body.
func TestWriteJSON(t *testing.T) {
	w := httptest.NewRecorder()
	WriteJSON(w, http.StatusCreated, CounterResult{Value: 3})
	if w.Code != http.StatusCreated || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got status %d and type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"value":3}` {
		t.Fatalf("got body %s", got)
	}
}
