#!/usr/bin/env bash
# Test 2, booking: a flash sale with 2,000 bookings per run, first on 1 event
# (high contention), then on 100 events (low). Run it from the repo root after
# scripts/deploy.sh:
#
#   ./loadtest/test2_booking.sh <stateless|stateful> [label]
#
# Settings (environment variables, all optional):
#   RUNS=3              runs per cell
#   USERS="5 10 20"     concurrent users
set -euo pipefail
test=booking
# shellcheck source=loadtest/common.sh
source "$(dirname "$0")/common.sh"
RUNS=${RUNS:-3}
USERS=${USERS:-5 10 20}

# reset_events <run> <count>: creates the run's events <run>-e0 ... with every
# seat free, 8 at a time; each try gives up after 15 seconds.
reset_events() {
	wait_ready 6
	seq 0 $(($2 - 1)) | xargs -P 8 -I{} \
		curl -sf --retry 5 --max-time 15 -o /dev/null -X POST -H "X-Test: $1-setup" "$http_url/events/$1-e{}/reset"
}

for events in 1 100; do
	contention=high
	if [ "$events" -gt 1 ]; then contention=low; fi
	for users in $USERS; do
		for r in $(seq 1 "$RUNS"); do
			run=$name-booking-$contention-u$users-r$r
			reset_events "$run" "$events"
			locust_run "$run" test2_booking.py "$users" "$events" "$run" 20 30 $(((2000 + users - 1) / users))
			save_state "$run" "$run" events e "$events"
		done
	done
done
finish
