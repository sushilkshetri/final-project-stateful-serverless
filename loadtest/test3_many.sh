#!/usr/bin/env bash
# Test 3, many objects: the counter load spread over 10,000 and then 100,000
# counters (30 s warm-up, 90 s measured). Every run of a size uses the same
# counters, like long-lived objects. Run it from the repo root after
# scripts/deploy.sh:
#
#   ./loadtest/test3_many.sh <stateless|stateful> [label]
#
# Settings (environment variables, all optional):
#   RUNS=3                    runs per cell
#   USERS="10 20"             concurrent users
#   COUNTERS="10000 100000"   how many counters the load is spread over
set -euo pipefail
test=many
# shellcheck source=loadtest/common.sh
source "$(dirname "$0")/common.sh"
RUNS=${RUNS:-3}
USERS=${USERS:-10 20}
COUNTERS=${COUNTERS:-10000 100000}

for counters in $COUNTERS; do
	for users in $USERS; do
		for r in $(seq 1 "$RUNS"); do
			run=$name-many-o$counters-u$users-r$r
			locust_run "$run" test3_many.py "$users" "$counters" "$name-many-o$counters" 30 90 0
		done
	done
done
finish
