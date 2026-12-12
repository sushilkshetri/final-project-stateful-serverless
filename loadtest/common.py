"""Shared Locust code for the three tests. Each test has its own file with
one kind of user on top of Base: test1_counter.py, test2_booking.py and
test3_many.py. Both sides serve the same HTTP API, so only --host changes
between them.

The test's .sh script starts Locust with the settings below. Every request is
written to <OUT>/<TEST>.<pid>.csv (one file per Locust process; the script
compresses them afterwards), so p50, p99, throughput and time to sell out are
computed from every request instead of from Locust's rounded statistics.

Settings (environment variables):
  TEST      name of the run; sent in the X-Test header and used in file names
  OUT       folder for the CSV files (default: the current folder)
  PREFIX    object ids start with this (default: TEST)
  OBJECTS   how many counters or events the load is spread over (default 1)
  START_AT  Unix time when the measured part starts. Before it, every user
            sends the same kind of requests as warm-up (marked "warmup" in the
            CSV), then all users pause for one second and start together.
            Default: now, so there is no warm-up.
  DURATION  seconds of measured load (default: until Locust stops)
  REQUESTS  measured requests per user (default 0, no limit; test 2 sets it)
"""

import csv
import itertools
import json
import os
import random
import time

import gevent
from locust import FastHttpUser, constant, task

TEST = os.environ.get("TEST", "local")
OUT = os.environ.get("OUT", ".")
PREFIX = os.environ.get("PREFIX", TEST)
OBJECTS = int(os.environ.get("OBJECTS", "1"))
START_AT = float(os.environ.get("START_AT", time.time()))
DURATION = float(os.environ.get("DURATION", "inf"))
REQUESTS = int(os.environ.get("REQUESTS", "0"))

QUIET = 1.0  # seconds with no requests between the warm-up and the measured part

_user_numbers = itertools.count()
_files = {}


def record(row):
    """Append one request to this process's CSV file."""
    pid = os.getpid()
    if pid not in _files:
        f = open(os.path.join(OUT, f"{TEST}.{pid}.csv"), "w", newline="", buffering=1)
        writer = csv.writer(f)
        writer.writerow(["phase", "start", "latency_ms", "object", "user", "status", "result", "seats_left"])
        _files[pid] = (f, writer)
    _files[pid][1].writerow(row)


def parse(resp):
    """Return the one-word result and the seats left from an answer."""
    if resp.status_code != 200:
        return "error", ""
    try:
        body = json.loads(resp.text or "{}")
    except ValueError:
        return "error", ""
    if "outcome" in body:
        return body["outcome"], body.get("seatsLeft", "")
    return "ok", ""


class Base(FastHttpUser):
    """Runs the warm-up, the pause and the measured part, and records every
    request. Subclasses say which request to send."""

    abstract = True
    wait_time = constant(0)  # closed loop: each user sends its next request as soon as it has an answer
    network_timeout = 30.0  # a request that takes longer counts as failed
    connection_timeout = 30.0

    def on_start(self):
        """Give the user a name that is unique across Locust processes."""
        self.uid = f"{os.getpid()}-{next(_user_numbers)}"
        self.rng = random.Random()  # seeded per user, so forked processes don't repeat each other
        self.done = 0  # measured requests sent
        self.warm = 0  # warm-up requests sent

    @task
    def step(self):
        """Send one request of the current phase, or wait."""
        now = time.time()
        if now < START_AT - QUIET:
            self.request("warmup")
            self.warm += 1
        elif now < START_AT:
            gevent.sleep(START_AT - now)
        elif now < START_AT + DURATION and (REQUESTS == 0 or self.done < REQUESTS):
            self.request("run")
            self.done += 1
        else:
            gevent.sleep(0.5)  # finished; wait for Locust to stop

    def call(self, phase, path, obj, body=None, user=""):
        """POST one request, time it, and record it."""
        label = TEST if phase == "run" else f"{TEST}-warmup"
        start = time.time()
        t0 = time.perf_counter()
        with self.client.request(
            "POST",
            path,
            json=body,
            name=path.replace(obj, "[id]"),
            headers={"X-Test": label},
            catch_response=True,
        ) as resp:
            ms = (time.perf_counter() - t0) * 1000
            result, seats_left = parse(resp)
            if resp.status_code == 200:
                resp.success()
            else:
                resp.failure(f"status {resp.status_code}")
        record([phase, f"{start:.6f}", f"{ms:.3f}", obj, user, resp.status_code, result, seats_left])
