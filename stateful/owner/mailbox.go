package owner

import (
	"context"
	"fmt"
	"log"
	"time"
)

// Stats describes how one request was handled. It goes into the per-request
// log line.
type Stats struct {
	QueueWait time.Duration // time in the mailbox before its batch started
	BatchSize int           // how many requests were handled in the same batch
	SaveTime  time.Duration // time spent saving that batch (0 if nothing changed)
}

// queueSize is how many requests can wait in one mailbox before callers
// have to wait to get in.
const queueSize = 64

// request is one call waiting in an object's mailbox.
type request struct {
	op       string
	args     []byte
	enqueued time.Time
	reply    chan response // size 1, so the owner never waits on a caller
}

// response is the owner's answer to one request.
type response struct {
	result any
	err    error
	stats  Stats
}

// mailbox is the owner of one object. Its run goroutine is the only code that
// ever touches the object. It works in batches: apply every waiting request in
// memory, save once, then reply to all of them.
type mailbox struct {
	kind  string
	id    string
	obj   Object
	store Store
	cfg   Config

	inbox  chan request
	done   chan struct{}    // closed when the owner has stopped
	onStop func(m *mailbox) // removes the mailbox from its host and closes done
}

// newMailbox creates the owner for one object. Start it with go m.run().
func newMailbox(kind, id string, obj Object, store Store, cfg Config, onStop func(*mailbox)) *mailbox {
	return &mailbox{
		kind:   kind,
		id:     id,
		obj:    obj,
		store:  store,
		cfg:    cfg,
		inbox:  make(chan request, queueSize),
		done:   make(chan struct{}),
		onStop: onStop,
	}
}

// run is the owner's loop. It loads the saved state, then handles batches
// until the object has been idle for cfg.IdleTimeout or a batch can't be
// saved. Everything ever confirmed to a caller is already in the store, so
// stopping never loses an answered request.
func (m *mailbox) run() {
	defer m.onStop(m)

	if err := m.load(); err != nil {
		log.Printf("owner %s/%s: load failed: %v", m.kind, m.id, err)
		return
	}

	idleCheck := time.NewTicker(max(m.cfg.IdleTimeout/2, time.Millisecond))
	defer idleCheck.Stop()
	lastActive := time.Now()

	for {
		select {
		case first := <-m.inbox:
			if !m.handleBatch(m.collectBatch(first)) {
				return // the batch wasn't saved: drop the unsaved memory and stop
			}
			lastActive = time.Now()

		case <-idleCheck.C:
			if len(m.inbox) == 0 && time.Since(lastActive) >= m.cfg.IdleTimeout {
				return // idle: go to sleep; the next request wakes a fresh owner
			}
		}
	}
}

// collectBatch returns first plus every request already waiting in the
// mailbox, up to cfg.MaxBatch. It never waits for more requests to arrive.
func (m *mailbox) collectBatch(first request) []request {
	batch := []request{first}
	for len(batch) < m.cfg.MaxBatch {
		select {
		case r := <-m.inbox:
			batch = append(batch, r)
		default:
			return batch
		}
	}
	return batch
}

// handleBatch applies the batch, saves once if anything changed, and only
// then replies. If applying or saving fails, nobody in the batch is told
// their request worked: they all get ErrNotSaved and handleBatch returns
// false, so the owner stops and its unsaved memory is thrown away.
func (m *mailbox) handleBatch(batch []request) bool {
	replies, changed, err := m.applyAll(batch, time.Now())

	var saveTime time.Duration
	if err == nil && changed {
		saveStart := time.Now()
		err = m.save()
		saveTime = time.Since(saveStart)
	}
	if err != nil {
		log.Printf("owner %s/%s: batch of %d not saved: %v", m.kind, m.id, len(batch), err)
		m.failAll(batch, err)
		return false
	}

	for i, r := range batch {
		replies[i].stats.SaveTime = saveTime
		r.reply <- replies[i]
	}
	return true
}

// applyAll runs every request in the batch against the object, in order. If
// the object panics, its memory can't be trusted any more, so applyAll returns
// an error and the whole batch is treated as not saved.
func (m *mailbox) applyAll(batch []request, started time.Time) (replies []response, changed bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("object panicked: %v", p)
		}
	}()

	replies = make([]response, len(batch))
	for i, r := range batch {
		result, ch, opErr := m.obj.Apply(r.op, r.args)
		replies[i] = response{
			result: result,
			err:    opErr,
			stats:  Stats{QueueWait: started.Sub(r.enqueued), BatchSize: len(batch)},
		}
		changed = changed || ch
	}
	return replies, changed, nil
}

// failAll tells every caller in the batch that their request was not applied.
func (m *mailbox) failAll(batch []request, cause error) {
	for _, r := range batch {
		r.reply <- response{err: fmt.Errorf("%w: %v", ErrNotSaved, cause)}
	}
}

// load restores the object's saved state. An object that was never saved
// keeps the starting state its Factory gave it.
func (m *mailbox) load() error {
	ctx, cancel := context.WithTimeout(context.Background(), m.cfg.StoreTimeout)
	defer cancel()

	data, found, err := m.store.Load(ctx, m.kind, m.id)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	return m.obj.Restore(data)
}

// save writes the object's current state to the store.
func (m *mailbox) save() error {
	data, err := m.obj.Snapshot()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.cfg.StoreTimeout)
	defer cancel()
	return m.store.Save(ctx, m.kind, m.id, data)
}

// call puts one request in the mailbox and waits for the owner's answer.
//
// ctx only limits the wait to get into the line. Once the request is queued,
// call waits for the answer even if ctx ends, because the request may already
// be applied and the caller needs to know the result. If the owner stops
// first, the request was never applied, and call returns errStopped so the
// host can retry on a fresh owner.
func (m *mailbox) call(ctx context.Context, op string, args []byte) (response, error) {
	req := request{op: op, args: args, enqueued: time.Now(), reply: make(chan response, 1)}

	select {
	case m.inbox <- req:
	case <-m.done:
		return response{}, errStopped
	case <-ctx.Done():
		return response{}, ctx.Err() // never queued, so never applied
	}

	select {
	case res := <-req.reply:
		return res, nil
	case <-m.done:
		// The owner may have answered just before it stopped.
		select {
		case res := <-req.reply:
			return res, nil
		default:
			return response{}, errStopped
		}
	}
}
