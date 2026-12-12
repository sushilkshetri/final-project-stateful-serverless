# shellcheck shell=bash
# Shared code for the three test scripts (test1_counter.sh, test2_booking.sh
# and test3_many.sh), which read it with "source". Each script runs its test
# against one deployed side, RUNS times per cell, and saves every result in
# experiments/results/raw/. Run them from the repo root after
# scripts/deploy.sh, for example:
#
#   ./loadtest/test1_counter.sh <stateless|stateful> [label]
#
# When the owner node was deployed with MAX_BATCH=1 (test 1), the stateful
# side's results are named "stateful-save-every". label, if given, is added to
# the side's name in the results, for any other variant you want to keep apart.
#
# PROCESSES (environment variable, default -1 = one per CPU core) sets how many
# Locust processes make the load. Each script lists its own other settings.
#
# Every run fills whole minutes: warm-up from a minute boundary t0, the
# measured part from t0 + warm-up, then nothing until the next boundary.
# CloudWatch keeps one data point per minute, so every minute of metrics
# belongs to exactly one run.

usage="usage: $(basename "$0") <stateless|stateful> [label]"
side=${1:?$usage}
label=${2:-}
case "$side" in stateless | stateful) ;; *) echo "$usage" >&2; exit 1 ;; esac
test=${test:?each test script sets test before reading this file}
PROCESSES=${PROCESSES:--1}

root=$(cd "$(dirname "$0")/.." && pwd)
out=$root/experiments/results/raw
mkdir -p "$out"
name=$side${label:+-$label}

# need <program>: stops with a message if program is not installed.
need() {
	if ! command -v "$1" >/dev/null; then
		echo "$1 is not installed (see README.md)" >&2
		exit 1
	fi
}
need curl
need python3
need locust

# The side's URL comes from the file scripts/deploy.sh writes, so this script
# also works on another machine that has a copy of the repo folder. For a
# trial against a server on your own machine, set HTTP_URL instead.
resources=$out/resources-$side.json

# output <name>: prints one value from the file deploy.sh wrote.
output() {
	python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))[sys.argv[2]]["value"])' "$resources" "$1"
}
if [ -n "${HTTP_URL:-}" ]; then
	http_url=$HTTP_URL
elif [ -f "$resources" ]; then
	http_url=$(output http_url)
	if [ "$side" = stateful ] && [ "$(output max_batch)" = 1 ]; then
		name=$side-save-every${label:+-$label}
	fi
else
	echo "$resources is missing: deploy first with ./scripts/deploy.sh $side" >&2
	exit 1
fi

# wait_ready <tries>: waits until the side answers, trying every 5 seconds,
# and stops the script if it never does. It runs before every run and every
# setup or state step, so a side that stops answering (for example when the
# Learner Lab session ends) stops the test within a minute instead of leaving
# hours of failed requests.
wait_ready() {
	for _ in $(seq 1 "$1"); do
		if curl -sf --max-time 15 -o /dev/null "$http_url/counters/ready"; then return 0; fi
		sleep 5
	done
	echo "$http_url is not answering. If it is on AWS, check that the Learner Lab session is running (green dot), then run this test again." >&2
	exit 1
}
wait_ready 60 # up to 5 minutes, for example while a new owner node starts

if [ ! -f "$out/runs.csv" ]; then
	echo "run,side,test,users,objects,t0,window_s,start_at,measured_s,cpu_warning" > "$out/runs.csv"
fi

# forget <run>: removes the results of an earlier run with the same name, so
# running a cell again replaces it instead of mixing two runs.
forget() {
	rm -f "$out/$1".[0-9]*.csv "$out/$1".[0-9]*.csv.gz "$out/$1.state.tsv" "$out/$1.locust.log" "$out/$1.cloudwatch.json"
	grep -v "^$1," "$out/runs.csv" >"$out/runs.csv.tmp" || true
	mv "$out/runs.csv.tmp" "$out/runs.csv"
}

# locust_run <run> <locust file> <users> <objects> <id prefix> <warm-up s> <measured s> <requests per user>:
# runs Locust for one run, from one minute boundary to the next, then
# compresses its request files and adds the run to runs.csv.
locust_run() {
	local run=$1 file=$2 users=$3 objects=$4 prefix=$5 warmup=$6 measured=$7 requests=$8
	wait_ready 6
	forget "$run"
	local window=$(((warmup + measured + 59) / 60 * 60))
	local now t0
	now=$(date +%s)
	t0=$(((now / 60 + 1) * 60))
	if [ $((t0 - now)) -lt 15 ]; then t0=$((t0 + 60)); fi
	sleep $((t0 - 10 - $(date +%s))) # start Locust 10 s early, so every user is up at t0

	echo "$run: $users users, $objects objects"
	TEST=$run OUT=$out PREFIX=$prefix OBJECTS=$objects START_AT=$((t0 + warmup)) DURATION=$measured REQUESTS=$requests \
		locust -f "$root/loadtest/$file" --headless --host "$http_url" \
		-u "$users" -r "$users" -t "$((t0 + window - $(date +%s)))s" --processes "$PROCESSES" --only-summary \
		>"$out/$run.locust.log" 2>&1 || true # Locust exits with 1 if any request failed; the CSV has the details
	if ! gzip -f "$out/$run".[0-9]*.csv 2>/dev/null; then
		echo "  warning: no request records for $run; see $out/$run.locust.log" >&2
	fi

	local cpu=0
	if grep -q "CPU usage above" "$out/$run.locust.log"; then
		cpu=1
		echo "  warning: the load machine's CPU was over 90%, so this run's latencies are not reliable" >&2
	fi
	echo "$run,$name,$test,$users,$objects,$t0,$window,$((t0 + warmup)),$measured,$cpu" >>"$out/runs.csv"
}

# The setup and state requests below go 8 at a time and are retried. Each
# try gives up after 15 seconds, so a request can't hang.

# save_state <run> <id prefix> <events|counters> <id letter> <count>: saves
# each object's final state as one line, "<id><tab><JSON answer>", for the
# checks in analyze.py.
save_state() {
	wait_ready 6
	local file="$out/$1.state.tsv"
	: >"$file"
	seq 0 $(($5 - 1)) | xargs -P 8 -I{} sh -c \
		'printf "%s\t%s\n" "$1" "$(curl -sf --retry 5 --max-time 15 "$2")" >>"$3"' _ "$2-$4{}" "$http_url/$3/$2-$4{}" "$file"
}


# finish: says where the results are and what to run after the last test.
finish() {
	echo "Done. Results are in $out."
	echo "About 5 minutes after your last run, and before teardown: python3 experiments/scripts/collect_cloudwatch.py"
}
