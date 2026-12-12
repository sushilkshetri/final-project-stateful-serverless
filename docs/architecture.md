# Architecture

How one request flows through each side, with the file that does each step.
Both sides have the same front: a public load balancer and one Fargate task
(1 vCPU, 2 GB, ARM) in the Learner Lab's default VPC.

## Stateless: a stateless service + DynamoDB

```
Locust ──HTTP──▶ Load balancer ──▶ Service on Fargate  sds-stateless-api ──▶ DynamoDB  sds-stateless
                                   (stateless/cmd/api)
```

A booking, `POST /events/concert1/book {"userId":"ram"}`:

1. `stateless/api/api.go`: Go's HTTP router picks the `book` handler, which
   checks the id and the body, then calls `db.Book`.
2. `stateless/db/booking.go`, in a loop:
   1. read the event with a strongly consistent `GetItem` (`dynamo.go`);
   2. `shared.CanBook` decides;
   3. `PutItem` only if `version` is still the one just read;
   4. if another request wrote first, DynamoDB rejects the write
      (`ConditionalCheckFailedException`); wait a random time (`retry.go`) and go
      back to 1.
3. `stateless/api/api.go` writes the log line and answers.

The service keeps nothing between requests, so every request pays a DynamoDB
round trip, and concurrent bookings of one event race at the version check.
A counter add is one `UpdateItem ... ADD value :one`, so it never retries.

## Stateful: single-owner objects

```
Locust ──HTTP──▶ Load balancer ──▶ Owner node on Fargate  sds-stateful-owner ──▶ DynamoDB  sds-stateful
                                   (stateful/cmd/owner)
```

The same booking:

1. `stateful/owner/server.go`: the route table says this route runs `book` on
   the object `event/concert1`; the handler reads the body and passes the call
   to the host.
2. `stateful/owner/host.go`: finds the object's mailbox, or wakes the object up
   (a new goroutine that loads its last save).
3. `stateful/owner/mailbox.go`: the request waits in the mailbox. The object's
   goroutine takes every waiting request as one batch, runs each one against
   memory (`stateful/objects/event.go` uses `shared.CanBook`), saves the event
   once (`storage.go`, one `PutItem`), and only then answers everyone in the
   batch.
4. The owner node writes the log line with the queue wait, batch size and save
   time, and answers.

With one owner node, it owns every object. More owner nodes would need a
router in front that picks the owner from the object's name; we test one, so
both sides use the same compute.

## Deployment

- `scripts/deploy.sh` builds the side's Docker image (`stateless/Dockerfile` or
  `stateful/Dockerfile`), pushes it to ECR and runs Terraform in
  `stateless/terraform` or `stateful/terraform`. Each side has its own load
  balancer, Fargate service, DynamoDB table, log group and dashboard.
- Everything runs as the Learner Lab's `LabRole`, in the default VPC. The tasks
  get public IP addresses so they reach ECR and DynamoDB without a NAT gateway;
  their security groups only let the load balancer in.
- `scripts/teardown.sh` destroys both sides.
