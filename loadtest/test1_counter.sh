#!/usr/bin/env bash
# Test 1, counter: Locust users add 1 to a random counter, back to back, first
# on 1 counter (every request on one hot object), then on 1,000. Run it from
# the repo root after scripts/deploy.sh:
#
#   ./loadtest/test1_counter.sh <stateless|stateful> [label]
#
# Settings (environment variables, all optional):
#   RUNS=3              runs per cell
#   USERS="5 10 20"     concurrent users
#   COUNTERS="1 1000"   how many counters the load is spread over
set -euo pipefail
test=counter
# shellcheck source=loadtest/common.sh
source "$(dirname "$0")/common.sh"
RUNS=${RUNS:-3}
USERS=${USERS:-5 10 20}
COUNTERS=${COUNTERS:-1 1000}

for counters in $COUNTERS; do
	for users in $USERS; do
		for r in $(seq 1 "$RUNS"); do
			run=$name-counter-o$counters-u$users-r$r
			prefix=$run-$(date +%s) # new counters every time, so they start at 0
			locust_run "$run" test1_counter.py "$users" "$counters" "$prefix" 20 30 0
			save_state "$run" "$prefix" counters c "$counters"
		done
	done
done
finish
