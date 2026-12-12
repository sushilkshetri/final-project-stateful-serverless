package db

import (
	"context"
	"errors"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"final-project-stateful-serverless/shared"
)

// pkName is the table's partition key.
const pkName = "pk"

// DynamoTable is the real table, in DynamoDB. Every item is keyed by
// pk = "<kind>#<id>", for example "event#concert1" or "counter#c1", the same
// layout the stateful side uses for its own table.
type DynamoTable struct {
	client *dynamodb.Client
	name   string
}

// DynamoTable must satisfy Table.
var _ Table = (*DynamoTable)(nil)

// NewDynamoTable uses the table called name through client.
func NewDynamoTable(client *dynamodb.Client, name string) *DynamoTable {
	return &DynamoTable{client: client, name: name}
}

// GetEvent reads one event with a strongly consistent read, so it always sees
// the latest saved write. A stale read would still be caught by the version
// check, but it would waste a write.
func (t *DynamoTable) GetEvent(ctx context.Context, id string) (Event, bool, error) {
	out, err := t.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(t.name),
		Key:            key("event", id),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return Event{}, false, err
	}
	if len(out.Item) == 0 {
		return Event{}, false, nil
	}

	var ev Event
	if err := attributevalue.UnmarshalMap(out.Item, &ev); err != nil {
		return Event{}, false, err
	}
	if ev.Tickets == nil {
		ev.Tickets = make(map[string]int)
	}
	return ev, true, nil
}

// PutEventIf writes the whole event as one item, with a condition, so that
// DynamoDB itself rejects the write if another request got there first. A
// rejected write still uses write capacity, so it is still billed.
func (t *DynamoTable) PutEventIf(ctx context.Context, id string, ev Event, expected int64) error {
	item, err := attributevalue.MarshalMap(ev)
	if err != nil {
		return err
	}
	item[pkName] = &types.AttributeValueMemberS{Value: "event#" + id}

	input := &dynamodb.PutItemInput{
		TableName: aws.String(t.name),
		Item:      item,
	}
	if expected == 0 {
		// Never saved: create it only if nobody else created it first.
		input.ConditionExpression = aws.String("attribute_not_exists(" + pkName + ")")
	} else {
		// Replace it only if it is still the version we read.
		input.ConditionExpression = aws.String("#version = :expected")
		input.ExpressionAttributeNames = map[string]string{"#version": "version"}
		input.ExpressionAttributeValues = map[string]types.AttributeValue{
			":expected": number(expected),
		}
	}

	_, err = t.client.PutItem(ctx, input)
	var lost *types.ConditionalCheckFailedException
	if errors.As(err, &lost) {
		return ErrConflict
	}
	return err
}

// ResetEvent sets the seats back to a full house and clears the tickets in
// one update. It moves the version up rather than setting it, so a booking
// that read the event before the reset can never overwrite it.
func (t *DynamoTable) ResetEvent(ctx context.Context, id string) error {
	_, err := t.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:        aws.String(t.name),
		Key:              key("event", id),
		UpdateExpression: aws.String("SET #seats = :seats, #seatsLeft = :seats, #tickets = :none ADD #version :one"),
		ExpressionAttributeNames: map[string]string{
			"#seats":     "seats",
			"#seatsLeft": "seatsLeft",
			"#tickets":   "tickets",
			"#version":   "version",
		},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":seats": number(shared.DefaultSeats),
			":none":  &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{}},
			":one":   number(1),
		},
	})
	return err
}

// AddCounter adds 1 with one atomic ADD. DynamoDB does the addition itself,
// so concurrent adds never conflict and there is nothing to retry. "value" is
// a reserved word in DynamoDB, hence the #value placeholder.
func (t *DynamoTable) AddCounter(ctx context.Context, id string) (int64, error) {
	out, err := t.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(t.name),
		Key:                       key("counter", id),
		UpdateExpression:          aws.String("ADD #value :one"),
		ExpressionAttributeNames:  map[string]string{"#value": "value"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":one": number(1)},
		ReturnValues:              types.ReturnValueUpdatedNew,
	})
	if err != nil {
		return 0, err
	}

	var c counterItem
	if err := attributevalue.UnmarshalMap(out.Attributes, &c); err != nil {
		return 0, err
	}
	return c.Value, nil
}

// GetCounter reads a counter with a strongly consistent read.
func (t *DynamoTable) GetCounter(ctx context.Context, id string) (int64, error) {
	out, err := t.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(t.name),
		Key:            key("counter", id),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return 0, err
	}
	if len(out.Item) == 0 {
		return 0, nil
	}

	var c counterItem
	if err := attributevalue.UnmarshalMap(out.Item, &c); err != nil {
		return 0, err
	}
	return c.Value, nil
}

// counterItem is how a counter is stored.
type counterItem struct {
	Value int64 `dynamodbav:"value"`
}

// key returns the DynamoDB key for one item.
func key(kind, id string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		pkName: &types.AttributeValueMemberS{Value: kind + "#" + id},
	}
}

// number turns n into a DynamoDB number.
func number(n int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(n, 10)}
}
