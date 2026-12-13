# Stateful vs Stateless Serverless

**Single-owner objects compared with a stateless service + DynamoDB, both on ECS Fargate.** CS6650 final project, Group 7.

A stateless service can't keep shared, changing data in memory, so the usual answer is a shared database. When many requests change the same item at once they race: the database rejects all but one write and the losers retry. We built our own version of the idea behind Cloudflare Durable Objects, where every object has exactly one owner that keeps its state in memory and handles its requests one at a time, and we compare the two on the same jobs.

| | Stateless (baseline) | Stateful (single-owner objects) |
|---|---|---|
| Front door | Load balancer, then one Fargate task running the Go service | Load balancer, then one Fargate task running the owner node |
| State lives in | DynamoDB, read and written on every request | The object's owner node, in memory, saved to DynamoDB |
| Many requests for one object | Run at once and race: version check, back off, retry | Wait in the object's mailbox; one save per batch |

Both sides use the same rules from `shared/` (100 seats, at most 2 tickets per user, a counter adds 1), serve the same HTTP routes, and run on the same size of Fargate task (1 vCPU, 2 GB, ARM), so the difference we measure is the state layer.

**Why there is no Lambda.** We first ran both sides behind API Gateway and Lambda, as in our proposal. AWS Academy's Learner Lab shuts down accounts that put load on Lambda, and the account we tested on was blocked during our first tests on December 10. So both sides now run on Fargate behind a load balancer; the stateless service is the same Go code the Lambda ran. We also dropped the chat test from our proposal to fit the time we had.

## The three tests

The load stays at 20 simulated users or fewer, the most we told the course staff we'd use.

1. **Counter (control):** one hot counter and 1,000 counters, with 5, 10 and 20 users. The stateful side runs twice: saving after every request, and saving once per batch.
2. **Booking:** 2,000 bookings on 1 event (high contention) and on 100 events (low), with 5, 10 and 20 users.
3. **Many objects and cost:** load spread over 10,000 and 100,000 counters, with 10 and 20 users; throughput and cost per million requests.

[docs/experiment-plan.md](docs/experiment-plan.md) has the exact setup and how each number is computed, [docs/decisions.md](docs/decisions.md) every design choice and why, and [docs/architecture.md](docs/architecture.md) how one request flows through each side.

## Results

114 runs on AWS (us-west-2), 3 per cell, 0 errors, and all 90 correctness checks passed (no overselling, no lost updates). Numbers below are at 20 users, the mean of 3 runs, from [`experiments/results/summary/cells.csv`](experiments/results/summary/cells.csv).

| Test | Stateless | Owner, batched | What it shows |
|---|---|---|---|
| 1. One hot counter | 1,033 rps, $0.65 per million | 956 rps, $0.20 per million | Batching (about 5.5 adds per save) makes the owner about 3× cheaper at nearly the same speed. Saving every request drops it to 271 rps. |
| 2. Booking, one hot event | 318 failed writes, sold out in 592 ms, p99 161 ms | 0 failed writes, sold out in 172 ms, p99 81 ms | Under contention the stateless side retries; the owner doesn't. Stateless also used 72% CPU vs 22%. |
| 2. Booking, 100 events | p99 32 ms | p99 29 ms | With little contention the two tie. |
| 3. 100,000 counters | 289 rps, $0.685 per million | 269 rps, $0.739 per million | With load spread out, the owner has 5 to 7% less throughput and costs up to 8% more; its memory reached 79% of 2 GB. |

**In short:** a single owner per object wins when many requests hit the same object, and only because it batches its saves. When load is spread across many objects, the stateless design is slightly faster and cheaper.

![Test 1](docs/report/figures/test1-counter.png)
![Test 2](docs/report/figures/test2-booking.png)
![Test 3](docs/report/figures/test3-many.png)

## Reports and slides

- [Experiments report](docs/report/experiments-report.pdf)
- [Slides](docs/report/slides.pdf)
- [Project management](docs/report/project-management.md) ([PDF](docs/report/project-management.pdf)): timeline, who did what, and how the plan changed
- [Proposal](docs/proposal/HW9-Project-Liftoff-Group7.pdf)

## How the code is organized

```
shared/            what both sides must do the same way
  rules.go           booking rules, the id check
  types.go           JSON shapes of requests and answers
  log.go             the per-request log line
  api.go             the HTTP routes, the server and the JSON answer
  aws.go             AWS and DynamoDB client settings
stateless/         the baseline: a stateless service + DynamoDB
  db/                DynamoDB table, version-checked booking, retry with backoff
  api/               the HTTP API handlers
  cmd/api            the service (Fargate on AWS, also runs locally)
  Dockerfile, terraform/
stateful/          single-owner objects
  owner/             the owner node: host, mailbox, storage, HTTP server
  objects/           Counter and Event
  cmd/owner          the owner node (Fargate on AWS, also runs locally)
  Dockerfile, terraform/
loadtest/          the three load tests, each in its own two files
  common.py, common.sh       what all three share (the Locust user base, the runner)
  test1_counter.py, .sh      test 1: counter
  test2_booking.py, .sh      test 2: booking
  test3_many.py, .sh         test 3: many objects
experiments/       what comes after a test: results, AWS numbers, tables, charts
  scripts/collect_cloudwatch.py
  analysis/analyze.py
  results/raw/, results/summary/, analysis/figures/
scripts/           deploy.sh, run_all.sh (every test, then collect and analyze), teardown.sh
docs/
```

The same tree as a picture, for slides: [docs/project-structure.png](docs/project-structure.png).

**Why the two sides share one Go module.** Each side's Docker image is compiled on its own, and Go copies every package a program imports into that program. So `shared/` is never deployed by itself and can't get in the way on AWS: each image carries its own copy. Sharing is what keeps the timing fair, because both sides check the same rules, parse the same JSON and write the same log line. The two sides never import each other, and each has its own program, Dockerfile and Terraform, so either one can be deployed, changed or torn down alone.

## Try it on your laptop

You need Go 1.26 and Python 3.10 or newer.

```bash
go mod tidy                         # downloads the Go modules and updates go.sum
python3 -m venv .venv               # Python packages go in .venv
source .venv/bin/activate           # again in every new terminal that runs tests
pip install -r requirements.txt
make test                           # gofmt, go vet, go test -race

# two terminals
go run ./stateful/cmd/owner         # owner node on :8080, saves JSON files in ./data
go run ./stateless/cmd/api          # stateless service on :8081, in-memory table

curl -X POST localhost:8080/events/concert1/reset
curl -X POST localhost:8080/events/concert1/book -d '{"userId":"ram"}'
curl localhost:8080/events/concert1
curl -X POST localhost:8081/counters/c1/add

# a short booking test against each side
HTTP_URL=http://localhost:8081 RUNS=1 USERS=10 ./loadtest/test2_booking.sh stateless
HTTP_URL=http://localhost:8080 RUNS=1 USERS=10 ./loadtest/test2_booking.sh stateful
python3 experiments/analysis/analyze.py
```

`make test-dynamo` runs the DynamoDB code against DynamoDB Local in Docker. Local numbers are only for trying things out; the two sides are compared on AWS.

## Run the experiments on AWS

Do the laptop section's setup first (`go mod tidy`, the Python packages, `make test`). You also need Terraform 1.5 or newer, the AWS CLI, and Docker running.

1. Start the Learner Lab and copy its AWS Details into `~/.aws/credentials`. Then `cp .env.example .env` and set `AWS_REGION`.
2. Deploy both sides. Each deploy creates the side's image registry (ECR) if it isn't there yet, builds and pushes the side's Docker image, then runs Terraform for everything else, which shows its plan and asks before changing anything. A deploy ends when the side answers.
   ```bash
   ./scripts/deploy.sh stateless
   ./scripts/deploy.sh stateful
   ```
3. Check that each side answers:
   ```bash
   curl -X POST "$(terraform -chdir=stateless/terraform output -raw http_url)/events/smoke/book" -d '{"userId":"me"}'
   curl -X POST "$(terraform -chdir=stateful/terraform output -raw http_url)/events/smoke/book" -d '{"userId":"me"}'
   ```
4. Run the tests from one machine for both sides, so both pay the same network trip (the test scripts read the URLs from `experiments/results/raw/resources-*.json`, which `deploy.sh` writes). Click Start Lab before each test: a Learner Lab session ends after 4 hours, and AWS refuses the account's requests until you start it again. If a side stops answering, the test script stops with a message; run that test again. After the first test, run `python3 experiments/analysis/analyze.py` and check that it prints no failed checks before going on.
   ```bash
   ./loadtest/test1_counter.sh stateless
   ./loadtest/test1_counter.sh stateful
   MAX_BATCH=1 ./scripts/deploy.sh stateful   # save after every request
   ./loadtest/test1_counter.sh stateful       # results named stateful-save-every
   ./scripts/deploy.sh stateful               # back to one save per batch
   ./loadtest/test2_booking.sh stateless
   ./loadtest/test2_booking.sh stateful
   ./loadtest/test3_many.sh stateless
   ./loadtest/test3_many.sh stateful
   ```
   Or run steps 4 to 6 with one command, `./scripts/run_all.sh` (`make run-all`). It runs the list above in that order, deploys the owner node again for the save-every runs and back (Terraform still asks before each deploy), then waits 5 minutes, collects and analyzes. If it stops, for example when the lab session ends, it prints the `STEPS="..."` to carry on with. `SMOKE=1 ./scripts/run_all.sh` (`make smoke`) is a 30-minute check first: one run of a few cells per test, which the full set later replaces. With `STATELESS_URL` and `STATEFUL_URL` set it runs against servers on your laptop instead.
5. About 5 minutes after the last run: `python3 experiments/scripts/collect_cloudwatch.py`
6. `python3 experiments/analysis/analyze.py` writes the tables to `experiments/results/summary/` and the charts to `experiments/analysis/figures/`.
7. `./scripts/teardown.sh` at the end of every session.

Each run takes about 2 minutes (3 for many objects), because it fills whole minutes so that every CloudWatch data point belongs to one run. The whole set takes about 4 hours, so it can be split over sessions: collect and tear down at the end of each one. While deployed, each side costs about $0.09 an hour (the Fargate task, its load balancer and their public IP addresses), plus DynamoDB for every write and read.

## Team

- **Sushil Khati Chhetri:** rebuilt both sides on Fargate, the tests and the deploy scripts
- **Omogbare Ekpenga:** reviews and merges, the run-all script and dashboards, ran test 3
- **Weitong Huang:** ran tests 1 and 2, wrote the experiments report
- **Jaymin Chang:** the stateless baseline design, local checks of the tests, PR reviews, project management write-up

The [project management doc](docs/report/project-management.md) has the full breakdown.
