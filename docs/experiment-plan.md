# Experiment plan

From the proposal (Part 5), without its chat test (see "Why there is no chat
test" in `decisions.md`). Each test has its own script in `loadtest/`
(`test1_counter.sh`, `test2_booking.sh`, `test3_many.sh`, run as
`<script> <side>`), which runs every cell of the test 3 times; the settings
below are its defaults and can be changed with environment variables (see the
top of the script).

| Test | Question | Expectation | Setup | Metrics |
|---|---|---|---|---|
| 1. Counter (control) | With no rules to check, is there any gap? | Near tie if the owner batches saves; a large gap if not | 1 hot counter and 1,000 counters; 5, 10 and 20 users; stateful side with batching and with `MAX_BATCH=1` | p50/p99, throughput |
| 2. Booking | What does contention cost each design? | Tie at low contention; owner wins at high contention | 100 seats, max 2 per user; 2,000 bookings on 1 event (high) or 100 events (low); 5, 10 and 20 users | p50/p99, time to sell out, failed writes, correctness |
| 3. Many objects + cost | When load is spread out, what does each cost? | Similar latency; the owner pays one read to wake each object; cost per request follows throughput and DynamoDB units | 10,000 and 100,000 counters; 10 and 20 users | Throughput, cost per million requests |

Both sides run as one Fargate task (1 vCPU, 2 GB, ARM) behind a load
balancer, and no run uses more than 20 simulated users (see "Why there is no
Lambda" in `decisions.md`).

## How one run works

All three tests use Locust (one file per test in `loadtest/`); each user sends its
next request as soon as it has an answer.

| | Test 1 | Test 2 | Test 3 |
|---|---|---|---|
| Objects | `<run>-<time>-c0` ..., new every run | `<run>-e0` ..., reset to 100 seats before the run | `<side>-many-o<N>-c0` ..., the same in every run of a size |
| Warm-up | 20 s, same counters | 20 s, on a separate event `<run>-warm` | 30 s, same counters |
| Measured | 30 s | 2,000 requests in total, split evenly over the users | 90 s |
| Run length | 1 minute | 1 minute | 2 minutes |

- Every run starts on a minute boundary and fills whole minutes, so each
  CloudWatch data point belongs to one run. Locust starts 10 seconds early so
  every user is up in time.
- After the warm-up all users pause for one second and start the measured part
  together.
- Booking: every 3 requests a new buyer arrives and picks one event (always the
  same event at high contention), so the third try meets the 2-ticket limit
  unless the event has sold out.

## How each number is computed (`experiments/analysis/analyze.py`)

- **p50 / p99:** over all measured requests of a run, failed ones included
  (a booking that gave up after 50 lost races is part of the tail), nearest
  rank. Failed requests are also counted in `errors`.
- **Throughput:** successful measured requests ÷ measured seconds.
- **Time to sell out** (booking, 1 event): from the start of the measured part
  to the moment the answer for the last seat (`booked`, 0 seats left) arrived.
- **Failed writes:** sum of `condition_failed` in the run's server log lines
  (CloudWatch Logs Insights). The stateful side never retries.
- **Correctness:**
  - booking: for every event, seats − seats left = tickets held, nobody holds
    more than 2, and the tickets equal the `booked` answers the users got;
  - counter: the counters add up to the adds that were answered.
- **Cost per million requests** (test 3): see "What the numbers mean" in
  `decisions.md`.
- **Cells:** mean and standard deviation over the 3 runs.

## Order of a session

1. Start the lab, then `./scripts/deploy.sh stateless` and
   `./scripts/deploy.sh stateful`
2. check that each side answers (README, step 3), then run the tests (step 4),
   clicking Start Lab before each one; running a cell again replaces its
   earlier results
3. 5 minutes later, `python3 experiments/scripts/collect_cloudwatch.py`
4. `./scripts/teardown.sh`
