"""Pulls CloudWatch numbers for every run in experiments/results/raw/runs.csv
that has none yet, into raw/<run>.cloudwatch.json, so every chart can be
rebuilt later. Run it about 5 minutes after your last run (CloudWatch needs a
few minutes to fill in) and before scripts/teardown.sh, which deletes the log
groups:

    python3 experiments/scripts/collect_cloudwatch.py

For each run it saves:
  metrics  totals over the run's minutes: load balancer requests, 5xx answers
           and capacity units; the Fargate task's CPU and memory; DynamoDB
           consumed read and write units, throttle events and failed
           conditional writes.
  logs     from the run's per-request log lines (test = run name), by
           operation and result: count, latency, retries, failed conditional
           writes (stateless), queue wait, batch size, save time (stateful).
"""

import csv
import json
import os
import sys
import time
from datetime import datetime, timezone

import boto3
from botocore.exceptions import BotoCoreError, ClientError

RAW = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "results", "raw")

# A stats result named like the field it reads (sum(retries) as retries) comes
# back empty from Logs Insights, so those two get a _sum name here and are
# renamed back in collect().
LOG_QUERY = """filter test = "{run}"
| stats count(*) as requests, avg(latency_ms) as avg_ms, pct(latency_ms, 50) as p50_ms,
  pct(latency_ms, 99) as p99_ms, sum(retries) as retries_sum, sum(condition_failed) as condition_failed_sum,
  avg(queue_wait_ms) as queue_wait_avg_ms, pct(queue_wait_ms, 99) as queue_wait_p99_ms,
  avg(batch_size) as batch_avg, max(batch_size) as batch_max, avg(save_ms) as save_avg_ms
  by op, result"""


def main():
    """Collect every run that has no CloudWatch file yet."""
    with open(os.path.join(RAW, "runs.csv")) as f:
        runs = list(csv.DictReader(f))
    todo = [r for r in runs if not os.path.exists(os.path.join(RAW, r["run"] + ".cloudwatch.json"))]
    print(f"{len(todo)} of {len(runs)} runs to collect")
    for run in todo:
        side = run["side"].split("-")[0]  # "stateful-save-every" -> "stateful"
        with open(os.path.join(RAW, f"resources-{side}.json")) as f:
            res = {k: v["value"] for k, v in json.load(f).items()}
        try:
            data = collect(run, res)
        except (BotoCoreError, ClientError) as err:
            # Nothing is written, so the next try picks this run up again.
            print(f"could not collect {run['run']}: {err}", file=sys.stderr)
            continue
        with open(os.path.join(RAW, run["run"] + ".cloudwatch.json"), "w") as f:
            json.dump(data, f, indent=1)
        print("collected", run["run"])


def collect(run, res):
    """Return the CloudWatch numbers for one run."""
    region = res["region"]
    start = int(run["t0"])
    end = start + int(run["window_s"])
    cw = boto3.client("cloudwatch", region_name=region)
    logs = boto3.client("logs", region_name=region)

    data = {"run": run["run"], "window": [start, end], "metrics": metrics(cw, res, start, end)}
    # Log lines are written when requests finish, so look a little past the end.
    rows = query(logs, res["log_groups"], start - 60, end + 120, LOG_QUERY.format(run=run["run"]))
    data["logs"] = [{k.removesuffix("_sum"): v for k, v in row.items()} for row in rows]
    # Sizes the cost calculation needs, so analyze.py works without the
    # account-specific resources file.
    data["sizes"] = {k: res[k] for k in ("task_cpu", "task_memory_mb") if k in res}
    return data


def metrics(cw, res, start, end):
    """Return each metric's total (or peak) over the run's minutes."""
    table = {"TableName": res["table"]}
    ecs = {"ClusterName": res["ecs_cluster"], "ServiceName": res["ecs_service"]}
    alb = {"LoadBalancer": res["alb_arn_suffix"]}
    queries = {
        "alb_requests": ("AWS/ApplicationELB", "RequestCount", alb, "Sum"),
        "alb_target_5xx": ("AWS/ApplicationELB", "HTTPCode_Target_5XX_Count", alb, "Sum"),
        "alb_lcu_avg": ("AWS/ApplicationELB", "ConsumedLCUs", alb, "Average"),
        "ecs_cpu_avg": ("AWS/ECS", "CPUUtilization", ecs, "Average"),
        "ecs_cpu_max": ("AWS/ECS", "CPUUtilization", ecs, "Maximum"),
        "ecs_memory_max": ("AWS/ECS", "MemoryUtilization", ecs, "Maximum"),
        "dynamodb_read_units": ("AWS/DynamoDB", "ConsumedReadCapacityUnits", table, "Sum"),
        "dynamodb_write_units": ("AWS/DynamoDB", "ConsumedWriteCapacityUnits", table, "Sum"),
        "dynamodb_read_throttles": ("AWS/DynamoDB", "ReadThrottleEvents", table, "Sum"),
        "dynamodb_write_throttles": ("AWS/DynamoDB", "WriteThrottleEvents", table, "Sum"),
        "dynamodb_condition_failed": ("AWS/DynamoDB", "ConditionalCheckFailedRequests", table, "Sum"),
    }

    ids = {f"m{i}": name for i, name in enumerate(queries)}
    resp = cw.get_metric_data(
        MetricDataQueries=[{
            "Id": qid,
            "MetricStat": {
                "Metric": {"Namespace": queries[name][0], "MetricName": queries[name][1],
                           "Dimensions": [{"Name": k, "Value": v} for k, v in queries[name][2].items()]},
                "Period": 60,
                "Stat": queries[name][3],
            },
        } for qid, name in ids.items()],
        StartTime=datetime.fromtimestamp(start, timezone.utc),
        EndTime=datetime.fromtimestamp(end, timezone.utc),
    )
    out = {}
    for result in resp["MetricDataResults"]:
        name, values = ids[result["Id"]], result["Values"]
        stat = queries[name][3]
        if not values:
            out[name] = None
        elif stat == "Sum":
            out[name] = sum(values)
        elif stat == "Maximum":
            out[name] = max(values)
        else:
            out[name] = sum(values) / len(values)
    return out


def query(logs, groups, start, end, text):
    """Run one Logs Insights query and return its rows as dicts."""
    qid = logs.start_query(logGroupNames=groups, startTime=start, endTime=end, queryString=text)["queryId"]
    while True:
        resp = logs.get_query_results(queryId=qid)
        if resp["status"] in ("Complete", "Failed", "Cancelled", "Timeout"):
            break
        time.sleep(1)
    if resp["status"] != "Complete":
        print("  log query", resp["status"], file=sys.stderr)
    return [{f["field"]: f["value"] for f in row} for row in resp.get("results", [])]


if __name__ == "__main__":
    main()
