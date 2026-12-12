package owner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// tally is a tiny Object for tests: "inc" adds one, "get" reads the number.
type tally struct {
	N int `json:"n"`
}

// Apply runs "inc" or "get".
func (t *tally) Apply(op string, _ []byte) (any, bool, error) {
	switch op {
	case "inc":
		t.N++
		return t.N, true, nil
	case "get":
		return t.N, false, nil
	default:
		return nil, false, ErrUnknownOp
	}
}

// Snapshot returns the tally as JSON.
func (t *tally) Snapshot() ([]byte, error) { return json.Marshal(t) }

// Restore loads a tally saved by Snapshot.
func (t *tally) Restore(data []byte) error { return json.Unmarshal(data, t) }

// flakyStore is a MemoryStore whose Save fails while fail is true.
type flakyStore struct {
	*MemoryStore
	fail atomic.Bool
}

// Save fails while fail is true.
func (s *flakyStore) Save(ctx context.Context, kind, id string, data []byte) error {
	if s.fail.Load() {
		return errors.New("disk full")
	}
	return s.MemoryStore.Save(ctx, kind, id, data)
}

// newTestHost creates a host that knows one kind of object: "tally".
func newTestHost(store Store, cfg Config) *Host {
	return NewHost(store, map[string]Factory{
		"tally": func(string) Object { return &tally{} },
	}, cfg)
}

// call is a shortcut for h.Call on the tally named "a".
func call(t *testing.T, h *Host, op string) (any, error) {
	t.Helper()
	result, _, err := h.Call(context.Background(), "tally", "a", op, nil)
	return result, err
}

// TestConcurrentCallsAreNeverLost sends 1,000 calls at once and checks that
// none was lost.
func TestConcurrentCallsAreNeverLost(t *testing.T) {
	h := newTestHost(NewMemoryStore(), Config{})

	const n = 1000
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := call(t, h, "inc"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	got, err := call(t, h, "get")
	if err != nil {
		t.Fatal(err)
	}
	if got != n {
		t.Fatalf("got %v, want %d", got, n)
	}
}

// TestSaveEveryRequestMode checks that MaxBatch 1 handles and saves every
// request on its own.
func TestSaveEveryRequestMode(t *testing.T) {
	h := newTestHost(NewMemoryStore(), Config{MaxBatch: 1})

	var wg sync.WaitGroup
	var bigBatch atomic.Bool
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, st, err := h.Call(context.Background(), "tally", "a", "inc", nil)
			if err != nil {
				t.Error(err)
			}
			if st.BatchSize != 1 {
				bigBatch.Store(true)
			}
		}()
	}
	wg.Wait()
	if bigBatch.Load() {
		t.Fatal("MaxBatch 1 must handle and save every request on its own")
	}
}

// TestStateSurvivesARestart checks that a new host on the same store sees the
// saved state.
func TestStateSurvivesARestart(t *testing.T) {
	store := NewMemoryStore()
	first := newTestHost(store, Config{})
	for range 5 {
		if _, err := call(t, first, "inc"); err != nil {
			t.Fatal(err)
		}
	}

	second := newTestHost(store, Config{}) // a new process, same storage
	got, err := call(t, second, "get")
	if err != nil {
		t.Fatal(err)
	}
	if got != 5 {
		t.Fatalf("got %v after restart, want 5", got)
	}
}

// TestFailedSaveIsNeverConfirmed checks that a change whose save failed is
// reported and thrown away.
func TestFailedSaveIsNeverConfirmed(t *testing.T) {
	store := &flakyStore{MemoryStore: NewMemoryStore()}
	h := newTestHost(store, Config{})

	if _, err := call(t, h, "inc"); err != nil { // n = 1, saved
		t.Fatal(err)
	}

	store.fail.Store(true)
	if _, err := call(t, h, "inc"); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("got %v, want ErrNotSaved", err)
	}

	store.fail.Store(false)
	got, err := call(t, h, "get")
	if err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("got %v, want 1: the unsaved inc must be thrown away", got)
	}
}

// waitAsleep waits until no object is awake, or fails after 2 seconds.
func waitAsleep(t *testing.T, h *Host) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for h.Active() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("object never went to sleep")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestIdleObjectSleepsAndWakesUp checks that an idle object leaves memory and
// comes back with its state.
func TestIdleObjectSleepsAndWakesUp(t *testing.T) {
	h := newTestHost(NewMemoryStore(), Config{IdleTimeout: 50 * time.Millisecond})
	if _, err := call(t, h, "inc"); err != nil {
		t.Fatal(err)
	}
	waitAsleep(t, h)

	got, err := call(t, h, "get")
	if err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("got %v after waking up, want 1", got)
	}
}

// TestUnknownKind checks calls to an object kind the host doesn't know.
func TestUnknownKind(t *testing.T) {
	h := newTestHost(NewMemoryStore(), Config{})
	_, _, err := h.Call(context.Background(), "nope", "a", "get", nil)
	if !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("got %v, want ErrUnknownKind", err)
	}
}

// TestStatusFor checks the status code for each kind of error.
func TestStatusFor(t *testing.T) {
	for err, want := range map[error]int{
		ErrBadArgs:               http.StatusBadRequest,
		ErrUnknownOp:             http.StatusBadRequest,
		ErrNotSaved:              http.StatusServiceUnavailable,
		ErrUnavailable:           http.StatusServiceUnavailable,
		context.DeadlineExceeded: http.StatusServiceUnavailable,
		errors.New("disk full"):  http.StatusInternalServerError,
	} {
		if got := statusFor(err); got != want {
			t.Errorf("statusFor(%v) = %d, want %d", err, got, want)
		}
	}
}
