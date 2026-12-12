// api is the stateless side's web service (see package api). On AWS it runs
// on ECS Fargate behind a load balancer with PORT=8080. Locally it serves the
// same routes on PORT (default 8081), so it can be tried with curl or Locust.
//
// Settings (environment variables):
//
//	PORT    the port to listen on (default 8081)
//	TABLE   the DynamoDB table (partition key "pk", a string). If it is not
//	        set, an in-memory table is used (local runs only).
//	DELAY   in-memory table only: pause added to every table call, standing
//	        in for a DynamoDB round trip (default 2ms)
package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"final-project-stateful-serverless/shared"
	"final-project-stateful-serverless/stateless/api"
	"final-project-stateful-serverless/stateless/db"
)

// main opens the table once and serves the API; every request shares the
// same DynamoDB client and its open connections.
func main() {
	table, err := openTable(context.Background())
	if err != nil {
		log.Fatalf("stateless api: %v", err)
	}
	a := &api.API{Table: table, Retry: db.DefaultPolicy}
	shared.Serve(a.Handler(), "8081")
}

// openTable returns the DynamoDB table named by TABLE, or an in-memory table
// when TABLE is not set.
func openTable(ctx context.Context) (db.Table, error) {
	name := os.Getenv("TABLE")
	if name == "" {
		delay, err := time.ParseDuration(cmp.Or(os.Getenv("DELAY"), "2ms"))
		if err != nil {
			return nil, fmt.Errorf("DELAY: %w", err)
		}
		log.Printf("TABLE is not set: using an in-memory table with a %v delay per call", delay)
		return db.NewMemoryTable(delay), nil
	}
	cfg, err := shared.AWSConfig(ctx)
	if err != nil {
		return nil, err
	}
	return db.NewDynamoTable(shared.NewDynamoClient(cfg), name), nil
}
