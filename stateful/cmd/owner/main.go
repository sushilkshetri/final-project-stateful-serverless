// owner is the owner node: an HTTP server that hosts single-owner objects
// (see package owner). It answers the same routes as the stateless side, so
// the load balancer sends test traffic straight to it.
//
// Settings (environment variables):
//
//	PORT       port to listen on (default 8080)
//	TABLE      DynamoDB table to save objects in (partition key "pk", a
//	           string). If it is not set, objects are saved as JSON files in
//	           DATA_DIR (local runs only).
//	DATA_DIR   folder for the JSON files (default ./data)
//	MAX_BATCH  most requests handled per save (default 100). MAX_BATCH=1
//	           saves after every request: the "save every request" mode that
//	           test 1 compares with batching.
package main

import (
	"cmp"
	"context"
	"log"
	"os"
	"strconv"

	"final-project-stateful-serverless/shared"
	"final-project-stateful-serverless/stateful/objects"
	"final-project-stateful-serverless/stateful/owner"
)

// main reads the settings, opens the store and serves the owner node.
func main() {
	store, err := openStore(context.Background())
	if err != nil {
		log.Fatalf("owner: %v", err)
	}
	maxBatch, err := strconv.Atoi(cmp.Or(os.Getenv("MAX_BATCH"), "100"))
	if err != nil || maxBatch < 1 {
		log.Fatalf("owner: MAX_BATCH must be a whole number of 1 or more, got %q", os.Getenv("MAX_BATCH"))
	}
	log.Printf("owner node: max batch %d", maxBatch)

	host := owner.NewHost(store, objects.Factories(), owner.Config{MaxBatch: maxBatch})
	shared.Serve(owner.NewServer(host), "8080")
}

// openStore saves objects to the DynamoDB table named by TABLE, or to JSON
// files in DATA_DIR when TABLE is not set.
func openStore(ctx context.Context) (owner.Store, error) {
	table := os.Getenv("TABLE")
	if table == "" {
		dir := cmp.Or(os.Getenv("DATA_DIR"), "data")
		log.Printf("TABLE is not set: saving objects as JSON files in %s", dir)
		return owner.NewFileStore(dir), nil
	}
	cfg, err := shared.AWSConfig(ctx)
	if err != nil {
		return nil, err
	}
	return owner.NewDynamoStore(shared.NewDynamoClient(cfg), table), nil
}
