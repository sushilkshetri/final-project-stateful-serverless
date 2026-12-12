package objects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"final-project-stateful-serverless/shared"
	"final-project-stateful-serverless/stateful/owner"
)

// book books one seat for userID and returns the outcome.
func book(t *testing.T, e *Event, userID string) shared.Outcome {
	t.Helper()
	args, err := json.Marshal(shared.BookArgs{UserID: userID})
	if err != nil {
		t.Fatal(err)
	}
	res, _, err := e.Apply("book", args)
	if err != nil {
		t.Fatalf("book for %s: %v", userID, err)
	}
	return res.(shared.BookResult).Outcome
}

// TestEventNeverOversells books 300 times on 100 seats, one booking at a
// time.
func TestEventNeverOversells(t *testing.T) {
	e := NewEvent()
	booked := 0
	for i := range 3 * shared.DefaultSeats {
		if book(t, e, fmt.Sprintf("user%d", i)) == shared.Booked {
			booked++
		}
	}
	if booked != shared.DefaultSeats || e.SeatsLeft != 0 {
		t.Fatalf("booked %d with %d seats left, want %d booked and 0 left", booked, e.SeatsLeft, shared.DefaultSeats)
	}
}

// TestEventTicketLimit checks that a user's third ticket is refused.
func TestEventTicketLimit(t *testing.T) {
	e := NewEvent()
	want := []shared.Outcome{shared.Booked, shared.Booked, shared.LimitReached}
	for i, w := range want {
		if got := book(t, e, "ram"); got != w {
			t.Fatalf("attempt %d: got %q, want %q", i+1, got, w)
		}
	}
	res, _, _ := e.Apply("get", nil)
	if want := (shared.EventInfo{Seats: 100, SeatsLeft: 98, Sold: 2, MaxPerUser: 2}); res != want {
		t.Fatalf("get got %+v, want %+v", res, want)
	}
}

// TestEventRejectsMissingUser checks that a booking without a user changes
// nothing.
func TestEventRejectsMissingUser(t *testing.T) {
	e := NewEvent()
	for _, body := range []string{`{}`, ``, `{"userId":`} {
		_, changed, err := e.Apply("book", []byte(body))
		if !errors.Is(err, owner.ErrBadArgs) || changed {
			t.Fatalf("body %q: got err=%v changed=%v, want ErrBadArgs and no change", body, err, changed)
		}
	}
}

// TestEventReset checks that a reset gives the event a full house again.
func TestEventReset(t *testing.T) {
	e := NewEvent()
	book(t, e, "ram")
	res, changed, err := e.Apply("reset", nil)
	if err != nil || !changed {
		t.Fatalf("got err=%v changed=%v", err, changed)
	}
	if want := (shared.EventInfo{Seats: 100, SeatsLeft: 100}); res != want {
		t.Fatalf("got %+v, want %+v", res, want)
	}
}

// TestEventSnapshotRestore checks that a saved event loads back the same.
func TestEventSnapshotRestore(t *testing.T) {
	e := NewEvent()
	book(t, e, "ram")
	book(t, e, "sita")

	data, err := e.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := NewEvent()
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e, restored) {
		t.Fatalf("restored %+v, want %+v", restored, e)
	}
}

// TestCounterAdd checks that each add adds 1.
func TestCounterAdd(t *testing.T) {
	c := NewCounter()
	for range 2 {
		if _, _, err := c.Apply("add", nil); err != nil {
			t.Fatal(err)
		}
	}
	if c.Value != 2 {
		t.Fatalf("got %d, want 2", c.Value)
	}
}

// newTestHost runs the real objects behind owners that save to store.
func newTestHost(store owner.Store) *owner.Host {
	return owner.NewHost(store, Factories(), owner.Config{})
}

// checkConcurrentBookings sends 400 bookings from 150 users at once through
// the owner, so most users try more than twice, and checks what was saved:
// that is what a restart would load.
func checkConcurrentBookings(t *testing.T, store owner.Store) {
	const requests, users = 400, 150
	host := newTestHost(store)
	ctx := context.Background()

	var mu sync.Mutex
	outcomes := map[shared.Outcome]int{}
	var wg sync.WaitGroup
	for i := range requests {
		wg.Add(1)
		go func(user string) {
			defer wg.Done()
			args, _ := json.Marshal(shared.BookArgs{UserID: user})
			res, _, err := host.Call(ctx, "event", "concert1", "book", args)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			outcomes[res.(shared.BookResult).Outcome]++
			mu.Unlock()
		}(fmt.Sprintf("user%d", i%users))
	}
	wg.Wait()

	if outcomes[shared.Booked] != shared.DefaultSeats {
		t.Fatalf("booked %d, want %d (all outcomes %v)", outcomes[shared.Booked], shared.DefaultSeats, outcomes)
	}

	// A new host on the same store is a restarted owner node.
	res, _, err := newTestHost(store).Call(ctx, "event", "concert1", "get", nil)
	if err != nil {
		t.Fatal(err)
	}
	info := res.(shared.EventInfo)
	if info.SeatsLeft != 0 || info.Sold != shared.DefaultSeats || info.MaxPerUser > shared.MaxTicketsPerUser {
		t.Fatalf("saved event %+v, want 0 seats left, %d sold, at most %d per user",
			info, shared.DefaultSeats, shared.MaxTicketsPerUser)
	}
}

// checkConcurrentCounterAdds sends 1,000 adds at once through the owner and
// checks the saved total.
func checkConcurrentCounterAdds(t *testing.T, store owner.Store) {
	const n = 1000
	host := newTestHost(store)
	ctx := context.Background()
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := host.Call(ctx, "counter", "c1", "add", nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	res, _, err := newTestHost(store).Call(ctx, "counter", "c1", "get", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.(shared.CounterResult).Value; got != n {
		t.Fatalf("got %d, want %d", got, n)
	}
}

// TestConcurrentBookingsThroughOwner runs the booking race through the owner,
// saving to memory.
func TestConcurrentBookingsThroughOwner(t *testing.T) {
	checkConcurrentBookings(t, owner.NewMemoryStore())
}

// TestConcurrentCounterAddsThroughOwner runs 1,000 adds at once through the
// owner, saving to memory.
func TestConcurrentCounterAddsThroughOwner(t *testing.T) {
	checkConcurrentCounterAdds(t, owner.NewMemoryStore())
}

// TestFileStoreSurvivesRestart runs the booking race with the owner saving to
// files, then reads them back.
func TestFileStoreSurvivesRestart(t *testing.T) {
	checkConcurrentBookings(t, owner.NewFileStore(t.TempDir()))
}

// TestDynamoStore runs the same checks with the owner saving to a real
// DynamoDB table. It runs only when DYNAMO_ENDPOINT is set, for example with
// DynamoDB Local:
//
//	docker run --rm -p 8000:8000 amazon/dynamodb-local
//	DYNAMO_ENDPOINT=http://localhost:8000 go test ./stateful/objects -run Dynamo -v
func TestDynamoStore(t *testing.T) {
	store := newDynamoTestStore(t)
	t.Run("bookings", func(t *testing.T) { checkConcurrentBookings(t, store) })
	t.Run("counter", func(t *testing.T) { checkConcurrentCounterAdds(t, store) })
}

// newDynamoTestStore creates an empty table in the DynamoDB at
// DYNAMO_ENDPOINT and deletes it when the test ends. It skips the test if
// DYNAMO_ENDPOINT is not set.
func newDynamoTestStore(t *testing.T) *owner.DynamoStore {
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
		AttributeDefinitions: []types.AttributeDefinition{{AttributeName: aws.String("pk"), AttributeType: types.ScalarAttributeTypeS}},
		KeySchema:            []types.KeySchemaElement{{AttributeName: aws.String("pk"), KeyType: types.KeyTypeHash}},
	})
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = client.DeleteTable(ctx, &dynamodb.DeleteTableInput{TableName: aws.String(name)})
	})
	return owner.NewDynamoStore(client, name)
}

// TestPublicRoutes checks that the owner node answers the routes both sides
// share, which are the ones the load tests use.
func TestPublicRoutes(t *testing.T) {
	srv := httptest.NewServer(owner.NewServer(newTestHost(owner.NewMemoryStore())))
	defer srv.Close()

	for _, tt := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{http.MethodPost, "/counters/c1/add", "", 200, `{"value":1}`},
		{http.MethodPost, "/counters/c1/add", "", 200, `{"value":2}`},
		{http.MethodGet, "/counters/c1", "", 200, `{"value":2}`},
		{http.MethodPost, "/events/e1/book", `{"userId":"ram"}`, 200, `{"outcome":"booked","seatsLeft":99}`},
		{http.MethodGet, "/events/e1", "", 200, `{"seats":100,"seatsLeft":99,"sold":1,"maxPerUser":1}`},
		{http.MethodPost, "/events/e1/reset", "", 200, `{"seats":100,"seatsLeft":100,"sold":0,"maxPerUser":0}`},
		{http.MethodPost, "/events/e1/book", `{}`, 400, `{"error":"bad arguments: body must be {\"userId\": \"...\"}"}`},
		{http.MethodPost, "/events/a.b/book", `{"userId":"ram"}`, 400, `{"error":"bad arguments: invalid id \"a.b\""}`},
		{http.MethodGet, "/healthz", "", 200, `{"activeObjects":2}`},
	} {
		req, err := http.NewRequest(tt.method, srv.URL+tt.path, strings.NewReader(tt.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(shared.TestHeader, "unit")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		out, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(out)); resp.StatusCode != tt.status || got != tt.want {
			t.Errorf("%s %s: got %d %s, want %d %s", tt.method, tt.path, resp.StatusCode, got, tt.status, tt.want)
		}
	}
}
