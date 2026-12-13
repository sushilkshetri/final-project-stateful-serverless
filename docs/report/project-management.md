# Project management: from proposal to final design

CS6650 Final Project, Group 7: Omogbare Ekpenga, Jaymin Chang, Weitong Huang, Sushil Khati Chhetri · December 2026

We planned single-owner objects against a Lambda + DynamoDB baseline with four tests, and finished with both designs on ECS Fargate and three tests. Two decisions shaped the project. A local model built before any AWS work (Nov 22) showed the owner only wins if it batches its saves, so batching became part of the design and test 1 measures it. Then on Dec 10 AWS Learner Lab suspended our account under Lambda load, twice, and course staff told us to move off Lambda; we rebuilt both sides on Fargate in one day, which also made compute identical on both sides.

## Timeline

| Date | Who | What happened |
| --- | --- | --- |
| Dec 13 | Weitong | Ran test 2 (booking, 36 runs) and merged its results (#11); wrote the 4-page experiments report |
| Dec 13 | Sushil | Merged the run script (#6) and dashboard panels (#7) after review |
| Dec 13 | Jaymin | Reviewed #6, #7 and #8: flagged that applying #7 mid-run would restart the task, a macOS bash 3.2 issue in #6, and that tests 1 and 3 ran from different laptops |
| Dec 13 | Weitong | Ran test 1 (counter, 54 runs) overnight and merged its results (#10) |
| Dec 12 | Omogbare | Ran test 3 (many objects and cost, 24 runs, 0 errors) and opened #8 |
| Dec 12 | Jaymin | Ran the Go tests and the load-test scripts locally against both sides to confirm they work; estimated the full AWS set at about $5 to $8 without Lambda |
| Dec 11 | Omogbare | Opened the one-command run script (#6) and dashboard log panels (#7) |
| Dec 11 | Sushil, Omogbare | Sushil rebuilt both sides on Fargate in a new repo as 5 PRs (stateless, stateful, tests 1 to 3); Omogbare reviewed and merged them |
| Dec 10 | Sushil | First counter runs on Lambda; Learner Lab suspended the account, then the replacement. Course staff advised moving off Lambda; Sushil wrote a bug report for Prof. Coady to pass to AWS |
| Nov 29 | Jaymin | Built the stateless baseline (conditional writes, backoff with jitter); against DynamoDB Local, 300 racing requests needed about 1,300 retries to sell 100 seats |
| Nov 23 | All | Submitted the Project Liftoff proposal and team charter, with the area split and the four-test plan |
| Nov 22 | Jaymin | Built the local Go model of both state layers; it showed the owner must batch its saves to win, which changed the design |
| Nov 14 | Sushil | Created the first repository and Go layout |
| Oct 26 | Team | Proposed the project in class from Weitong's deck |

## Who worked on what

The charter gave each member one area to own and a neighbor's area to review. After the Lambda pivot, Sushil rewrote the code for every area, and the others moved to reviewing, running the tests and writing.

| Member | Planned area (charter, Nov 23) | What they did |
| --- | --- | --- |
| Sushil Khati Chhetri | Repo, CI, deploy and teardown scripts, fairness rules | Created both repos; rebuilt both sides and all three tests on Fargate after the shutdown; wrote the AWS bug report; merged #6 and #7 |
| Jaymin Chang | Stateless baseline (DynamoDB design, conditional writes, retries), booking test; reviewer for Sushil and Omogbare | Built the local model and preliminary results; drafted the liftoff proposal; built the first stateless baseline; reviewed the rebuilt code and #6 to #8; drafted the stateless and booking report sections |
| Weitong Huang | Stateful side (owner node, mailbox, saving), counter test | Made the October proposal deck; ran tests 1 and 2 on AWS; wrote the experiments report |
| Omogbare Ekpenga | Load generation, dashboards, cost test | Reviewed and merged the five rebuild PRs; wrote the run script and dashboard panels; ran test 3 |

## How we broke the problem down

1. **One question, two designs.** Every design choice was made so the two sides differ only in the state layer: the same Go rules in `shared/`, the same HTTP routes, the same per-request log line, and after the pivot the same compute.
2. **Model first, AWS second.** The local model (Nov 22) let us find the batching effect for free before spending lab credit, and gave us expectations to check the AWS results against.
3. **One test per tradeoff.** The counter is the control with no contention cost, booking isolates contention, and many objects isolates spread-out load and cost. The chat test was dropped to fit the time we had.
4. **One PR per piece.** The rebuild came in as five PRs (stateless, stateful, one per test), then one PR per test's results, each reviewed before merging. Design choices and their reasons are in `docs/decisions.md`.
5. **Runs a teammate can repeat.** Each test is one script, results land in `experiments/results/`, and `analyze.py` turns them into the tables and charts, with correctness checked after every run.

## Problems we hit and how we handled them

| Problem | Effect | What we did |
| --- | --- | --- |
| Learner Lab suspended the account under Lambda load (Dec 10), then the replacement | Lost the Lambda baseline four days before the deadline | Moved both sides to Fargate on course staff's advice; left the Dec 10 Lambda runs out of the results; capped load at 20 users |
| The rewrite conflicted with the old repo | Sushil deleted it and started a new one, so the Nov 14 to Dec 10 commit history, including the first stateless baseline, is not in the final repo | Recorded here; the earlier work is described in the proposal and this writeup |
| Lab credit reset to $50, billed per request | Fear that the full test set would not fit | Without API Gateway and Lambda, the full set cost an estimated $5 to $8, so no tests were cut |
| The test script would not run for Sushil at first | Unclear whether the code or the setup was wrong | Jaymin ran every script locally against both sides; they worked, which pointed to setup (Locust not installed, missing deploy output, expired lab session) |
| Tests ran from different laptops | Latency includes each laptop's round trip (about 18 ms vs 67 ms) | Both sides of each test ran from the same laptop; the report compares sides within a test, never latency across tests |
| Omogbare's limited time Dec 10 to 14 (planned) | Risk to the test 3 runs | He front-loaded the run script and dashboards; Jaymin was named backup runner; he ran test 3 on Dec 12 |

## Where things ended up

- **Code and experiments:** 114 runs on AWS across three tests (54 counter, 36 booking, 24 many objects), with 0 errors; all 90 counter and booking runs passed the correctness checks. Raw results, summaries and charts are in `experiments/`; the scripts that produced them are in `loadtest/` and `experiments/analysis/`.
- **Design record:** every design choice and its reason is in `docs/decisions.md`, including why there is no Lambda and no chat test.
- **Experiments report:** the 4-page PDF in this submission.
- **Not done:** owner failure and recovery, routing across several owner nodes, and the chat test. These are the first items of future work.
