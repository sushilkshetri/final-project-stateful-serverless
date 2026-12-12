package shared

import (
	"context"
	"net/http"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

// AWSConfig loads the AWS settings both sides use: credentials and region
// from the environment, ~/.aws, or the ECS task role. Its HTTP client keeps
// up to 256 idle connections to DynamoDB instead of the SDK's 10, so the
// services don't open new TLS connections all the time under load.
func AWSConfig(ctx context.Context) (aws.Config, error) {
	client := awshttp.NewBuildableClient().WithTransportOptions(func(t *http.Transport) {
		t.MaxIdleConns = 512
		t.MaxIdleConnsPerHost = 256
	})
	return config.LoadDefaultConfig(ctx, config.WithHTTPClient(client))
}

// NewDynamoClient creates a DynamoDB client. If DYNAMO_ENDPOINT is set, for
// example http://localhost:8000 for DynamoDB Local in the tests, it is used
// instead of AWS.
func NewDynamoClient(cfg aws.Config) *dynamodb.Client {
	return dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) {
		if endpoint := os.Getenv("DYNAMO_ENDPOINT"); endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
	})
}
