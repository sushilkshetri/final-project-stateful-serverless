package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"final-project-stateful-serverless/shared"
)

// fast is a patient retry policy with short waits, so the tests run quickly
// and never give up.
var fast = Policy{MaxAttempts: 1000, BaseDelay: 50 * time.Microsecond, MaxDelay: 2 * time.Millisecond}

// losingTable wraps a Table and makes the next n writes lose the race, as if
// another request had written first each time. Not for concurrent use.
type losingTable struct {
	Table
	n int
}

// PutEventIf fails with ErrConflict while n is above 0.
func (l *losingTable) PutEventIf(ctx context.Context, id string, ev Event, expected int64) error {
	if l.n > 0 {
		l.n--
		return ErrConflict
	}
	return l.Table.PutEventIf(ctx, id, ev, expected)
}

// book books one seat on "concert1" and fails the test on any error.
func book(t *testing.T, table Table, user string) (shared.BookResult, Stats) {
	t.Helper()
	res, st, err := Book(context.Background(), table, fast, "concert1", user)
	if err != nil {
		t.Fatalf("book for %s: %v", user, err)
	}
	return res, st
}

// checkConcurrentBookings sends 400 bookings from 150 users at once, so most
// users try more than twice, and checks that exactly 100 seats were sold,
// that the saved event agrees, and that nobody holds more than 2 tickets.
func checkConcurrentBookings(t *testing.T, table Table, p Policy) {
	const requests, users = 400, 150
	ctx := context.Background()

	var mu sync.Mutex
	outcomes := map[shared.Outcome]int{}
	var thrownAway atomic.Int64
	var wg sync.WaitGroup
	for i := range requests {
		wg.Add(1)
		go func(user string) {
			defer wg.Done()
			res, st, err := Book(ctx, table, p, "concert1", user)
			if err != nil {
				t.Error(err)
				return
			}
			thrownAway.Add(int64(st.ConditionFailed))
			mu.Lock()
			outcomes[res.Outcome]++
			mu.Unlock()
		}(fmt.Sprintf("user%d", i%users))
	}
	wg.Wait()

	if outcomes[shared.Booked] != shared.DefaultSeats {
		t.Fatalf("booked %d, want %d (all outcomes %v)", outcomes[shared.Booked], shared.DefaultSeats, outcomes)
	}
	ev, err := LoadEvent(ctx, table, "concert1")
	if err != nil {
		t.Fatal(err)
	}
	info := ev.Info()
	if info.SeatsLeft != 0 || info.Sold != shared.DefaultSeats || info.MaxPerUser > shared.MaxTicketsPerUser {
		t.Fatalf("saved event %+v, want 0 seats left, %d sold, at most %d per user",
			info, shared.DefaultSeats, shared.MaxTicketsPerUser)
	}
	t.Logf("%d writes were thrown away because another booking won the race", thrownAway.Load())
}

// TestConcurrentBookingsNeverOversell runs the booking race against the
// in-memory table.
func TestConcurrentBookingsNeverOversell(t *testing.T) {
	// The delay makes every read and write take a moment, so the bookings
	// really overlap and race each other, like requests against DynamoDB.
	checkConcurrentBookings(t, NewMemoryTable(200*time.Microsecond), fast)
}

// TestTicketLimit checks that a user's third ticket is refused.
func TestTicketLimit(t *testing.T) {
	table := NewMemoryTable(0)
	want := []shared.Outcome{shared.Booked, shared.Booked, shared.LimitReached}
	for i, w := range want {
		if res, _ := book(t, table, "ram"); res.Outcome != w {
			t.Fatalf("attempt %d: got %q, want %q", i+1, res.Outcome, w)
		}
	}
}

// TestVersionCheck checks that a write only succeeds from the version it
// read.
func TestVersionCheck(t *testing.T) {
	table := NewMemoryTable(0)
	ctx := context.Background()
	ev := NewEvent()

	ev.Version = 1
	if err := table.PutEventIf(ctx, "concert1", ev, 0); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if err := table.PutEventIf(ctx, "concert1", ev, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("second create: got %v, want ErrConflict", err)
	}

	ev.Version = 2
	if err := table.PutEventIf(ctx, "concert1", ev, 1); err != nil {
		t.Fatalf("write from version 1: %v", err)
	}
	if err := table.PutEventIf(ctx, "concert1", ev, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write from version 1: got %v, want ErrConflict", err)
	}
}

// TestLostRaceIsRetried checks that a booking that loses twice still books,
// and counts both lost writes.
func TestLostRaceIsRetried(t *testing.T) {
	table := &losingTable{Table: NewMemoryTable(0), n: 2}

	res, st := book(t, table, "ram")
	if res.Outcome != shared.Booked || res.SeatsLeft != shared.DefaultSeats-1 {
		t.Fatalf("got %+v, want booked with %d left", res, shared.DefaultSeats-1)
	}
	if st.ConditionFailed != 2 || st.Retries != 2 {
		t.Fatalf("got %+v, want 2 rejected writes and 2 retries", st)
	}
}

// TestGivesUpAfterMaxAttempts checks that a booking stops after MaxAttempts
// lost races and saves nothing.
func TestGivesUpAfterMaxAttempts(t *testing.T) {
	table := &losingTable{Table: NewMemoryTable(0), n: 1000}
	p := Policy{MaxAttempts: 3, BaseDelay: time.Microsecond, MaxDelay: time.Microsecond}

	_, st, err := Book(context.Background(), table, p, "concert1", "ram")
	if !errors.Is(err, ErrTooManyRetries) {
		t.Fatalf("got %v, want ErrTooManyRetries", err)
	}
	if st.ConditionFailed != 3 || st.Retries != 2 {
		t.Fatalf("got %+v, want 3 rejected writes and 2 retries", st)
	}
	if _, found, _ := table.GetEvent(context.Background(), "concert1"); found {
		t.Fatal("nothing should have been saved")
	}
}

// TestResetStartsOver checks that a reset clears the event and that later
// bookings pass the version check.
func TestResetStartsOver(t *testing.T) {
	table := NewMemoryTable(0)
	ctx := context.Background()
	book(t, table, "ram")

	if err := table.ResetEvent(ctx, "concert1"); err != nil {
		t.Fatal(err)
	}
	ev, err := LoadEvent(ctx, table, "concert1")
	if err != nil {
		t.Fatal(err)
	}
	if ev.Seats != 100 || ev.SeatsLeft != 100 || len(ev.Tickets) != 0 || ev.Version != 2 {
		t.Fatalf("after reset got %+v, want 100 free seats, no tickets, version 2", ev)
	}

	// A booking after the reset passes the version check.
	if res, _ := book(t, table, "ram"); res.Outcome != shared.Booked || res.SeatsLeft != 99 {
		t.Fatalf("got %+v, want booked with 99 left", res)
	}
}

// TestRetryDelayStaysInLimits checks that every wait is between 0 and the
// doubling limit.
func TestRetryDelayStaysInLimits(t *testing.T) {
	p := Policy{BaseDelay: 10 * time.Millisecond, MaxDelay: 80 * time.Millisecond}
	for attempt := 1; attempt <= 8; attempt++ {
		limit := min(p.BaseDelay<<(attempt-1), p.MaxDelay)
		for range 200 {
			if d := p.Delay(attempt); d < 0 || d > limit {
				t.Fatalf("attempt %d: delay %v outside 0..%v", attempt, d, limit)
			}
		}
	}
}

// checkConcurrentCounterAdds sends 1,000 adds at once and checks the total.
func checkConcurrentCounterAdds(t *testing.T, table Table) {
	const n = 1000
	ctx := context.Background()
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := table.AddCounter(ctx, "c1"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	got, err := table.GetCounter(ctx, "c1")
	if err != nil || got != n {
		t.Fatalf("got %d (err %v), want %d", got, err, n)
	}
}

// TestConcurrentCounterAdds runs 1,000 adds at once against the in-memory
// table.
func TestConcurrentCounterAdds(t *testing.T) {
	checkConcurrentCounterAdds(t, NewMemoryTable(0))
}

// TestDynamoTable runs the same checks against a real DynamoDB table. It runs
// only when DYNAMO_ENDPOINT is set, for example with DynamoDB Local:
//
//	docker run --rm -p 8000:8000 amazon/dynamodb-local
//	DYNAMO_ENDPOINT=http://localhost:8000 go test ./stateless/db -run Dynamo -v
func TestDynamoTable(t *testing.T) {
	table := newDynamoTestTable(t)
	patient := Policy{MaxAttempts: 1000, BaseDelay: time.Millisecond, MaxDelay: 50 * time.Millisecond}

	t.Run("bookings", func(t *testing.T) { checkConcurrentBookings(t, table, patient) })
	t.Run("counter", func(t *testing.T) { checkConcurrentCounterAdds(t, table) })
	t.Run("reset", func(t *testing.T) {
		ctx := context.Background()
		if err := table.ResetEvent(ctx, "concert1"); err != nil {
			t.Fatal(err)
		}
		res, _, err := Book(ctx, table, patient, "concert1", "ram")
		if err != nil || res.Outcome != shared.Booked || res.SeatsLeft != 99 {
			t.Fatalf("got %+v (err %v), want booked with 99 left", res, err)
		}
	})
}

// newDynamoTestTable creates an empty table in the DynamoDB at DYNAMO_ENDPOINT
// and deletes it when the test ends. It skips the test if DYNAMO_ENDPOINT is
// not set.
func newDynamoTestTable(t *testing.T) *DynamoTable {
	t.Helper()
	if os.Getenv("DYNAMO_ENDPOINT") == "" {
		t.Skip("DYNAMO_ENDPOINT is not set")
	}
	// DynamoDB Local accepts any region and keys.
	for key, value := range map[string]string{"AWS_REGION": "us-west-2", "AWS_ACCESS_KEY_ID": "local", "AWS_SECRET_ACCESS_KEY": "local"} {
		if os.Getenv(key) == "" {
			t.Setenv(key, value)
		}
	}

	ctx := context.Background()
	cfg, err := shared.AWSConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client := shared.NewDynamoClient(cfg)
	name := fmt.Sprintf("test-%d", time.Now().UnixNano())
	_, err = client.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName:            aws.String(name),
		BillingMode:          types.BillingModePayPerRequest,
		AttributeDefinitions: []types.AttributeDefinition{{AttributeName: aws.String(pkName), AttributeType: types.ScalarAttributeTypeS}},
		KeySchema:            []types.KeySchemaElement{{AttributeName: aws.String(pkName), KeyType: types.KeyTypeHash}},
	})
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = client.DeleteTable(ctx, &dynamodb.DeleteTableInput{TableName: aws.String(name)})
	})
	return NewDynamoTable(client, name)
}
