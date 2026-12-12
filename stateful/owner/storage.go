package owner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"final-project-stateful-serverless/shared"
)

// Store is where owners save their objects' state. Only an object's owner
// ever writes its entry, so a Store needs no conflict checks.
type Store interface {
	// Load returns the saved state for kind/id. found is false if nothing
	// has been saved for it yet.
	Load(ctx context.Context, kind, id string) (data []byte, found bool, err error)

	// Save replaces the saved state for kind/id.
	Save(ctx context.Context, kind, id string, data []byte) error
}

// MemoryStore keeps state in a map. It is for tests: everything is lost when
// the process exits.
type MemoryStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

// NewMemoryStore creates an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{data: make(map[string][]byte)}
}

// Load returns a copy of the saved bytes for kind/id.
func (s *MemoryStore) Load(_ context.Context, kind, id string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	d, ok := s.data[kind+"/"+id]
	if !ok {
		return nil, false, nil
	}
	return append([]byte(nil), d...), true, nil
}

// Save stores a copy of data for kind/id.
func (s *MemoryStore) Save(_ context.Context, kind, id string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.data[kind+"/"+id] = append([]byte(nil), data...)
	return nil
}

// FileStore saves each object as a JSON file at <dir>/<kind>/<id>.json. It is
// for running the owner node on your own machine. On ECS the owner uses
// DynamoStore, because a task's disk is wiped when the task is replaced.
type FileStore struct {
	dir string
}

// NewFileStore creates a FileStore that writes under dir.
func NewFileStore(dir string) *FileStore {
	return &FileStore{dir: dir}
}

// Load reads the file for kind/id, if there is one.
func (s *FileStore) Load(_ context.Context, kind, id string) ([]byte, bool, error) {
	path, err := s.path(kind, id)
	if err != nil {
		return nil, false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// Save writes the file for kind/id. It writes a temporary file first and then
// renames it, so a crash in the middle never leaves a half-written file.
func (s *FileStore) Save(_ context.Context, kind, id string, data []byte) error {
	path, err := s.path(kind, id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// path builds the file path for kind/id. It refuses names that could point
// outside dir, such as "../secrets".
func (s *FileStore) path(kind, id string) (string, error) {
	if !shared.ValidID(kind) || !shared.ValidID(id) {
		return "", fmt.Errorf("unsafe object name %q/%q", kind, id)
	}
	return filepath.Join(s.dir, kind, id+".json"), nil
}

// pkName is the partition key of the owner's DynamoDB table.
const pkName = "pk"

// DynamoStore saves each object as one DynamoDB item with key
// pk = "<kind>#<id>". The object's JSON fields become normal attributes (for
// example seatsLeft), so the table can be read for checks without waking any
// owner up.
//
// Only an object's owner writes its item, so a plain PutItem is enough: no
// condition expressions and no retries on conflict.
type DynamoStore struct {
	client *dynamodb.Client
	table  string
}

// NewDynamoStore uses the table called table through client.
func NewDynamoStore(client *dynamodb.Client, table string) *DynamoStore {
	return &DynamoStore{client: client, table: table}
}

// Load reads the item for kind/id with a strongly consistent read and turns
// its attributes back into the object's JSON.
func (s *DynamoStore) Load(ctx context.Context, kind, id string) ([]byte, bool, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.table),
		Key:            itemKey(kind, id),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return nil, false, err
	}
	if len(out.Item) == 0 {
		return nil, false, nil
	}
	delete(out.Item, pkName)

	var fields map[string]any
	if err := attributevalue.UnmarshalMap(out.Item, &fields); err != nil {
		return nil, false, err
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// Save writes the object's JSON fields as one item, replacing the old one.
// Numbers pass through as float64, which is exact for whole numbers up to
// 2^53, far above any count in this project.
func (s *DynamoStore) Save(ctx context.Context, kind, id string, data []byte) error {
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("snapshot must be a JSON object: %w", err)
	}
	item, err := attributevalue.MarshalMap(fields)
	if err != nil {
		return err
	}
	for k, v := range itemKey(kind, id) {
		item[k] = v
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table),
		Item:      item,
	})
	return err
}

// itemKey returns the DynamoDB key for kind/id.
func itemKey(kind, id string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		pkName: &types.AttributeValueMemberS{Value: kind + "#" + id},
	}
}
