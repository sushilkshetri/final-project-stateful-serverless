#!/usr/bin/env bash
# Runs the whole experiment with one command: every test on both sides
# (README, step 4), then, about 5 minutes after the last run, the CloudWatch
# numbers and the analysis (steps 5 and 6). Run it from the repo root after
# both sides are deployed with scripts/deploy.sh:
#
#   ./scripts/run_all.sh                        # everything, 3 runs per cell (about 4 hours)
#   SMOKE=1 ./scripts/run_all.sh                # 1 run of a few cells per test (about 30 minutes)
#   STEPS="2-stateful 3-stateless 3-stateful" ./scripts/run_all.sh   # carry on after a stop
#
# The steps, in the order they run (STEPS picks some of them):
#   1-stateless  1-stateful  1-save-every  2-stateless  2-stateful  3-stateless  3-stateful
# <n>-<side> runs loadtest/test<n>_*.sh on that side. 1-save-every runs test 1
# on the stateful side with the owner node saving after every request: before
# it the owner node is deployed again with MAX_BATCH=1, and before the next
# stateful step it is deployed again with batching. Terraform shows its plan
# and asks before each of those deploys, so stay near the terminal for them.
#
# A Learner Lab session ends after 4 hours. Click Start Lab before you begin
# and again now and then while it runs (it restarts the 4 hours). If a side
# stops answering, the test script stops, and so does this script; it prints
# the STEPS that are left, so you can start the lab again and carry on.
#
# Settings (environment variables, all optional):
#   STEPS         the steps to run (default: all of them; with SMOKE=1, all but 1-save-every)
#   SMOKE=1       a short check that everything works: 1 run per cell, 10 users,
#                 1 counter in test 1 and 10,000 in test 3. Its runs are r1 of
#                 the full set's cells, so the full set replaces them later.
#   COLLECT_WAIT  seconds to wait before collecting CloudWatch numbers (default 300)
#   STATELESS_URL, STATEFUL_URL
#                 run against servers on your own machine instead of AWS, for
#                 example http://localhost:8081 and http://localhost:8080. Then
#                 there are no deploys and nothing is collected from CloudWatch.
#                 The local owner node has one batch setting, so 1-save-every is
#                 skipped; start it with MAX_BATCH=1 and run test 1 by hand.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
raw=$root/experiments/results/raw
unset HTTP_URL # each side's URL is set below, never one for both

all_steps="1-stateless 1-stateful 1-save-every 2-stateless 2-stateful 3-stateless 3-stateful"
SMOKE=${SMOKE:-0}
if [ "$SMOKE" = 1 ]; then
	export RUNS=1 USERS=10
	STEPS=${STEPS:-${all_steps/ 1-save-every/}}
else
	STEPS=${STEPS:-$all_steps}
fi
COLLECT_WAIT=${COLLECT_WAIT:-300}

local_run=0
if [ -n "${STATELESS_URL:-}${STATEFUL_URL:-}" ]; then local_run=1; fi

# url <side>: prints the URL to test the side at, or nothing on AWS (the test
# scripts then read it from the file scripts/deploy.sh wrote).
url() {
	if [ "$local_run" = 1 ]; then
		if [ "$1" = stateless ]; then echo "${STATELESS_URL:-}"; else echo "${STATEFUL_URL:-}"; fi
	fi
}

# Check every step before starting, so a typo doesn't stop the run hours in.
for step in $STEPS; do
	case "$step" in
	[123]-stateless | [123]-stateful | 1-save-every) ;;
	*)
		echo "unknown step $step; the steps are: $all_steps" >&2
		exit 1
		;;
	esac
	side=${step#*-}
	if [ "$side" = save-every ]; then side=stateful; fi
	if [ "$local_run" = 1 ] && [ -z "$(url "$side")" ]; then
		echo "step $step needs the $side side's URL: set ${side^^}_URL" >&2
		exit 1
	fi
	if [ "$local_run" = 0 ] && [ ! -f "$raw/resources-$side.json" ]; then
		echo "the $side side isn't deployed: run ./scripts/deploy.sh $side first" >&2
		exit 1
	fi
done

# max_batch: prints the batch setting the deployed owner node runs with.
max_batch() {
	python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["max_batch"]["value"])' "$raw/resources-stateful.json"
}

# owner_batch <n>: deploys the owner node again if it doesn't run with
# MAX_BATCH=n. 100 is deploy.sh's default, one save per batch.
owner_batch() {
	if [ "$(max_batch)" != "$1" ]; then
		echo "== deploying the owner node with MAX_BATCH=$1"
		MAX_BATCH=$1 ./scripts/deploy.sh stateful
	fi
}

left=$STEPS
ran=0
# On a stop, say how to carry on from the step that didn't finish.
trap 'status=$?; if [ $status -ne 0 ] && [ -n "$left" ]; then
	echo >&2
	echo "Stopped. Start the lab if its session ended, then carry on with:" >&2
	smoke=""; if [ "$SMOKE" = 1 ]; then smoke="SMOKE=1 "; fi
	echo "  ${smoke}STEPS=\"${left# }\" ./scripts/run_all.sh" >&2
fi' EXIT

for step in $STEPS; do
	n=${step%%-*}
	side=${step#*-}
	case "$n" in
	1) script=test1_counter.sh ;;
	2) script=test2_booking.sh ;;
	3) script=test3_many.sh ;;
	esac
	counters="" # empty: the test script's own default
	if [ "$SMOKE" = 1 ] && [ "$n" != 2 ]; then
		if [ "$n" = 1 ]; then counters=1; else counters=10000; fi
	fi

	if [ "$side" = save-every ]; then
		if [ "$local_run" = 1 ]; then
			echo "== skipping $step on a local run (see the top of this script)"
			left=${left#*"$step"}
			continue
		fi
		side=stateful
		owner_batch 1
	elif [ "$side" = stateful ] && [ "$local_run" = 0 ]; then
		owner_batch 100
	fi

	echo "== $step ($(date +%H:%M))"
	HTTP_URL=$(url "$side") COUNTERS=$counters ./loadtest/"$script" "$side"
	left=${left#*"$step"}
	ran=1
done

if [ "$local_run" = 0 ]; then
	if [ "$(max_batch)" != 100 ]; then
		echo "note: the owner node still saves after every request; ./scripts/deploy.sh stateful puts batching back"
	fi
	if [ "$ran" = 1 ]; then
		echo "== waiting $COLLECT_WAIT s for CloudWatch to fill in, then collecting"
		sleep "$COLLECT_WAIT"
		python3 experiments/scripts/collect_cloudwatch.py
	fi
fi
python3 experiments/analysis/analyze.py
echo "Done. Tables: experiments/results/summary/  Charts: experiments/analysis/figures/"
if [ "$local_run" = 0 ]; then
	echo "When you are finished for this session: ./scripts/teardown.sh"
fi
