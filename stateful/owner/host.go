package owner

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Config tunes the owners. Zero fields get the defaults shown below.
type Config struct {
	MaxBatch     int           // most requests handled per save (default 100)
	IdleTimeout  time.Duration // an object with no requests for this long goes to sleep (default 10m)
	StoreTimeout time.Duration // time limit for one load or save (default 5s)
}

// withDefaults returns c with every zero field set to its default.
func (c Config) withDefaults() Config {
	if c.MaxBatch <= 0 {
		c.MaxBatch = 100
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = 10 * time.Minute
	}
	if c.StoreTimeout <= 0 {
		c.StoreTimeout = 5 * time.Second
	}
	return c
}

// Host keeps at most one running owner per object. An object is woken up
// (loaded) by its first request and goes back to sleep when it is idle.
type Host struct {
	store     Store
	factories map[string]Factory
	cfg       Config

	mu     sync.Mutex
	owners map[string]*mailbox // key: "kind/id"
}

// NewHost creates a host. factories maps each object kind ("event",
// "counter") to the function that creates a new object of that kind.
func NewHost(store Store, factories map[string]Factory, cfg Config) *Host {
	return &Host{
		store:     store,
		factories: factories,
		cfg:       cfg.withDefaults(),
		owners:    make(map[string]*mailbox),
	}
}

// maxAttempts is how many owners Call tries before giving up. Call only
// retries when the request was never applied, so retrying is always safe.
const maxAttempts = 3

// Call sends one operation to the object kind/id and returns its result and
// how it was handled. If the object is asleep, Call wakes it up first.
func (h *Host) Call(ctx context.Context, kind, id, op string, args []byte) (any, Stats, error) {
	for range maxAttempts {
		m, err := h.owner(kind, id)
		if err != nil {
			return nil, Stats{}, err
		}

		res, err := m.call(ctx, op, args)
		if errors.Is(err, errStopped) {
			continue // never applied: try again on a fresh owner
		}
		if err != nil {
			return nil, Stats{}, err
		}
		return res.result, res.stats, res.err
	}
	return nil, Stats{}, ErrUnavailable
}

// Active returns how many objects are awake right now. The health check
// shows it.
func (h *Host) Active() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.owners)
}

// owner returns the running owner for kind/id, starting one if needed. The new
// owner loads its saved state inside its own goroutine, so this lock is never
// held during I/O.
func (h *Host) owner(kind, id string) (*mailbox, error) {
	newObject, ok := h.factories[kind]
	if !ok {
		return nil, ErrUnknownKind
	}
	key := kind + "/" + id

	h.mu.Lock()
	defer h.mu.Unlock()

	if m, ok := h.owners[key]; ok {
		return m, nil
	}
	m := newMailbox(kind, id, newObject(id), h.store, h.cfg, h.remove)
	h.owners[key] = m
	go m.run()
	return m, nil
}

// remove is called by an owner when it stops. It forgets the owner, so the
// next request starts a fresh one, and closes done so waiting callers know.
// Because the old owner has already stopped, two owners never run at once.
func (h *Host) remove(m *mailbox) {
	key := m.kind + "/" + m.id

	h.mu.Lock()
	if h.owners[key] == m {
		delete(h.owners, key)
	}
	h.mu.Unlock()

	close(m.done)
}
