# Design decisions

Every choice the code makes and why, so the report can explain it. A change
to one of these updates this file too.

## Language and runtime
- Go on both sides, so the language is not a variable.
- Both sides run the same way: one Fargate task on Graviton (ARM64) with
  1 vCPU and 2 GB, behind its own Application Load Balancer, in us-west-2.

## Why there is no Lambda
- The proposal put the stateless side on API Gateway and Lambda, and the
  stateful side behind a Lambda that forwarded requests to the owner node.
- On Dec 10, during our first counter runs, Learner Lab shut down the account
  we tested on because of the load on Lambda (the course staff confirmed
  this). We got a new account and moved both sides off Lambda and API Gateway.
- Both sides now use the same compute, so the comparison is between the two
  designs: one owner per object that batches its saves, against a stateless
  service that uses conditional writes. The compute type is no longer a
  variable.
- The load stays small: at most 20 simulated users at a time, which is what
  we told the course staff we would use.
- The Dec 10 runs used Lambda. They are kept as preliminary data and are not
  mixed with these runs.

## Why there is no chat test
- The proposal had a fourth test, chat broadcast. We dropped it: the
  comparison of the two designs on shared state doesn't need it, and we didn't
  have the time. Its stateless side would also have needed API Gateway
  WebSockets and Lambda.

## What the two sides share
- `shared/` holds everything that must be the same on both sides: the rules
  (`CanBook`: 100 seats, at most 2 tickets per user; a counter adds 1), the
  JSON shapes, the per-request log line, the HTTP routes and the AWS client
  settings (256 idle connections per host instead of the SDK's 10, default
  retries).
- Sharing is safe on AWS because Go compiles every imported package into each
  program: each side's Docker image carries its own copy, and nothing in
  `shared/` is deployed by itself.
- The sides never import each other, and each has its own programs, Dockerfile
  and Terraform, so either one can be deployed or torn down alone.

## The HTTP front door
- Both sides answer the same five routes with Go's standard HTTP server:
  `POST /events/{id}/book`, `POST /events/{id}/reset`, `GET /events/{id}`,
  `POST /counters/{id}/add`, `GET /counters/{id}`. The load balancer checks
  `GET /healthz`.
- The stateless service (`stateless/cmd/api`) looks up the handler for the
  route. The owner node (`stateful/cmd/owner`) turns each route into one
  operation on one object, for example `POST /events/{id}/book` becomes `book`
  on `event/{id}`, and then runs it like any other call
  (`stateful/owner/server.go`).
- The same programs run on a laptop with the same code: the owner node saves
  JSON files there and the stateless service uses an in-memory table.

## One owner node (stateful)
- We run one owner node, so it owns every object.
- With more owner nodes, a router in front would pick the owner from the
  object's name (for example a hash of `kind/id`), and the list of owners
  could not change during a run, or objects would move mid-run. We don't test
  more than one, so both sides run one task.

## The owner node (stateful)
- One Go process on ECS hosts many objects. Each object has one goroutine and
  a mailbox (`stateful/owner/mailbox.go`), so its requests run one at a time
  against memory and need no locks.
- The owner takes every waiting request as one batch (up to `MAX_BATCH`,
  default 100), applies them in memory, saves once, and only then replies. Nobody
  is told "booked" before it is saved. `MAX_BATCH=1` is the "save every
  request" mode that test 1 compares with batching.
- If a save fails, everyone in that batch gets "not saved" (503), the owner
  stops, and the next request reloads the last good save.
- An object with no requests for 10 minutes leaves memory; its state is already
  saved.
- On AWS the owner saves to DynamoDB with a plain `PutItem`. Only the owner
  writes its object's item, so no conditions are needed.
- ECS stops the old owner task before starting a new one
  (`minimum_healthy_percent = 0`, `maximum_percent = 100`), so two owners of
  the same object never run at once. The stateless service uses the same
  setting so both sides deploy the same way.
- Container logs use the awslogs driver in non-blocking mode on both sides, so
  a slow log pipe can never hold up a request.

## How the stateless side stays correct
- The service keeps nothing between requests. Every booking reads the event
  with a strongly consistent `GetItem`, checks the rules, and writes with
  `PutItem` only if `version` is still the one it read
  (`stateless/db/booking.go`). A rejected write is counted in
  `condition_failed`, and DynamoDB still bills it.
- After a lost race it waits a random time between 0 and a limit that starts at
  5 ms and doubles up to 200 ms (full jitter), then starts over. After 50 lost
  races it gives up and answers 503.
- The counter is one `UpdateItem` with `ADD`, so it never retries.

## DynamoDB table design
- One on-demand table per side, partition key `pk` (string) =
  `"<kind>#<id>"`, for example `event#concert1` or `counter#c1`.
- An event item has `seats`, `seatsLeft` and `tickets` (user to count). The
  stateless side adds `version`. Both sides write the same item, so a write
  costs about the same on both.

## Fairness rules and how the scripts keep them
- Same load generator (Locust, on one laptop) for both sides, so every request
  on both sides pays the same network trip to the region. The trip also adds
  some noise; the 3 runs per cell and the times measured inside AWS (server
  logs, CloudWatch) help separate it. At 20 users Locust needs little CPU, but
  a run where it reports its CPU above 90% is still flagged by the test script
  and `analyze.py`, because its latencies are not reliable.
- Same warm-up, left out: every run first sends the same kind of requests for
  20 to 30 seconds (marked `warmup`), pauses for one second, and then all users
  start the measured part at the same moment (`START_AT`).
- 3 runs per cell; the analysis reports the mean and the standard deviation.
- Same region and the same task size on both sides; both read DynamoDB with
  strongly consistent reads.
- Every run fills whole minutes, so each CloudWatch data point (one per minute)
  belongs to exactly one run.
- No automatic retries in Locust or in the services: retrying a booking whose
  answer was lost could book twice.
- No run starts from another run's state: events are reset before every
  booking run, and every counter run uses new counters. Test 3 reuses its
  counters on purpose, like long-lived objects.
- The test scripts check that the side answers before every run and stop if it
  doesn't, so they never keep sending load at a side that is gone.
- AWS is torn down after every session.

## What the numbers mean
- End-to-end latency, throughput and time to sell out come from the load
  generator, which records every request (`experiments/results/raw/`). These
  are the numbers the two sides are compared on.
- The server log lines explain where the time went. Both sides log `ts, side,
  test, object_id, op, result, latency_ms`; the stateful side adds
  `queue_wait_ms, batch_size, save_ms`, the stateless side `retries,
  condition_failed`. Both lines are written inside the service, so
  `latency_ms` covers nearly the same span on both: from when the handler
  starts to when the answer is ready, without the network or the load balancer.
- One CloudWatch dashboard per side (created by Terraform) shows, per minute,
  the load balancer's requests, 5xx answers and time to answer, the task's CPU
  and memory, and DynamoDB units, throttles and (stateless) failed conditional
  writes. `collect_cloudwatch.py` saves the same numbers for each run.
- Under those, each dashboard has Logs Insights panels from the per-request
  log lines, per minute, so a latency difference can be traced to its cause
  while a run is going: the time spent inside the service (p50, p99) on both
  sides; queue wait, save time and batch size on the owner node; retries and
  failed conditional writes on the stateless side. They are queries, not
  metrics, so they cost nothing until the dashboard is opened, and then only
  the (small) amount of log data scanned.
- Correctness is checked after every booking and counter run from the final
  state of the objects (`analyze.py`). A request that failed may or may not
  have been applied, so a mismatch with failed requests is reported as
  "unknown", not as a bug.
- Cost per million requests: everything a run used during its minutes (the
  Fargate task's vCPU and memory hours, the load balancer's hours and LCUs,
  and DynamoDB read and write units) divided by the requests sent in those
  minutes, at us-west-2 list prices. The formula is the same on both sides, so
  the difference comes from the DynamoDB units each request needs and from
  how many requests the task serves. The CloudWatch logs written for the
  measurements are left out on both sides.
- Local runs are not compared between the sides: the in-memory table waits
  2 ms on every call and the owner's file store doesn't.

## AI and outside sources
- The code was written with help from an AI coding assistant and checked with
  the unit tests, the race detector, and local runs of every test.
- Batching saves and replying only after the save follow Cloudflare's Durable
  Objects (write coalescing and output gates).
- Backoff with full jitter follows the AWS Architecture Blog post "Exponential
  Backoff And Jitter".

## Code and the preliminary model
The code in this repo was written fresh with the same design as the local
model in Part 6 of the proposal. It is not a port of that model.
