"""Turns the raw results into tables and charts. Run it after
collect_cloudwatch.py (or right after the test scripts, for local trials):

    python3 experiments/analysis/analyze.py

Reads experiments/results/raw/ and writes:
  experiments/results/summary/runs.csv    one row per run
  experiments/results/summary/cells.csv   mean and standard deviation over the runs of each cell
  experiments/analysis/figures/*.png      the charts for the report and slides

Latency, throughput and time to sell out come from the load generator's record
of every request, measured part only (the warm-up is left out). Failed writes,
retries, batch sizes, CPU and cost come from CloudWatch.
"""

import glob
import json
import math
import os
import re

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402
from matplotlib.ticker import FuncFormatter  # noqa: E402
import numpy as np  # noqa: E402
import pandas as pd  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
RAW = os.path.join(HERE, "..", "results", "raw")
SUMMARY = os.path.join(HERE, "..", "results", "summary")
FIGURES = os.path.join(HERE, "figures")

# AWS list prices in USD for us-east-1 and us-west-2, checked December 2026.
PRICE = {
    "dynamodb_write_unit": 0.625 / 1e6,  # on-demand
    "dynamodb_read_unit": 0.125 / 1e6,
    "fargate_vcpu_hour": 0.03238,  # Linux/ARM
    "fargate_gb_hour": 0.00356,
    "alb_hour": 0.0225,
    "alb_lcu_hour": 0.008,
}

# One fixed color per side, in the same order on every chart.
PALETTE = ["#257de0", "#f47230", "#00b894", "#6a4ce2"]
TEXT, MUTED, GRID = "#191919", "#666666", "#e6e6e6"


def main():
    """Summarize every run, then every cell, then draw the charts."""
    runs = pd.read_csv(os.path.join(RAW, "runs.csv"))
    per_run = pd.DataFrame([summarize(run) for run in runs.to_dict("records")])

    os.makedirs(SUMMARY, exist_ok=True)
    os.makedirs(FIGURES, exist_ok=True)
    per_run.to_csv(os.path.join(SUMMARY, "runs.csv"), index=False)
    per_cell = cells(per_run)
    per_cell.to_csv(os.path.join(SUMMARY, "cells.csv"), index=False)

    colors = {side: PALETTE[i % len(PALETTE)] for i, side in enumerate(sorted(per_run["side"].unique(), key=side_order))}
    draw_all(per_cell, colors)
    report(per_run, per_cell)


def side_order(side):
    """Sort sides as stateless, stateful, then stateful variants."""
    return (0 if side == "stateless" else 1 if side == "stateful" else 2, side)


# ---------- one run ----------


def summarize(run):
    """Return the numbers for one run."""
    reqs = load_requests(run["run"])
    out = {k: run[k] for k in ("run", "side", "test", "users", "objects")}
    out["cpu_warning"] = run["cpu_warning"]
    if reqs.empty:
        out["check"] = "no request records"
        return out

    measured = reqs[reqs["phase"] == "run"]
    ok = measured[measured["status"] == 200]
    out["requests"] = len(measured)
    out["errors"] = len(measured) - len(ok)
    # Failed requests count too: a booking that gave up after 50 lost races
    # is part of the tail a user would see.
    out["p50_ms"] = percentile(measured["latency_ms"], 50)
    out["p99_ms"] = percentile(measured["latency_ms"], 99)

    if run["test"] == "booking":
        last_seat = ok[(ok["result"] == "booked") & (ok["seats_left"] == 0)]
        if run["objects"] == 1 and len(last_seat):
            end = (last_seat["start"] + last_seat["latency_ms"] / 1000).min()
            out["sell_out_ms"] = (end - run["start_at"]) * 1000
        out["check"] = check_booking(measured, load_state(run["run"]))
    else:
        out["throughput_rps"] = len(ok) / run["measured_s"]
        if run["test"] == "counter":
            out["check"] = check_counter(reqs, load_state(run["run"]))

    cw = load_json(run["run"] + ".cloudwatch.json")
    if cw:
        out.update(from_cloudwatch(cw))
        out["cost_per_million_usd"] = cost_per_million(run, reqs, cw)
    return out


def check_booking(measured, state):
    """Check a booking run: nothing oversold, nobody over 2 tickets, and every
    "booked" answer the users got is a ticket in the saved event."""
    booked = measured[measured["result"] == "booked"]
    problems = []
    per_buyer = booked.groupby("user").size()
    if (per_buyer > 2).any():
        problems.append(f"{int((per_buyer > 2).sum())} buyers were told 'booked' more than twice")
    for obj, info in state:
        if info is None:
            problems.append(f"{obj}: no final state")
            continue
        answers = int((booked["object"] == obj).sum())
        if info["seatsLeft"] < 0 or info["seats"] - info["seatsLeft"] != info["sold"]:
            problems.append(f"{obj}: seats and tickets disagree {info}")
        if info["maxPerUser"] > 2:
            problems.append(f"{obj}: a user holds {info['maxPerUser']} tickets")
        if info["sold"] != answers:
            problems.append(f"{obj}: {info['sold']} tickets saved, {answers} 'booked' answers")
    return verdict(problems, int((measured["status"] != 200).sum()))


def check_counter(reqs, state):
    """Check a counter run: the counters add up to the adds that were
    answered (warm-up included, since it uses the same counters)."""
    answered = int((reqs["status"] == 200).sum())
    failed = int((reqs["status"] != 200).sum())
    missing = [obj for obj, info in state if info is None]
    if missing:
        return f"unknown: no final state for {len(missing)} counters"
    total = sum(info["value"] for _, info in state)
    if total == answered:
        return "pass"
    return verdict([f"counters add up to {total}, but {answered} adds were answered"], failed)


def verdict(problems, failed):
    """Turn a list of problems into "pass", "FAIL: ..." or "unknown: ...". A
    request that failed may or may not have been applied, so with failures a
    mismatch is not proof of a bug."""
    if not problems:
        return "pass"
    if failed:
        return f"unknown: {failed} requests failed; " + "; ".join(problems[:3])
    return "FAIL: " + "; ".join(problems[:3])


def from_cloudwatch(cw):
    """Pick the server-side numbers out of a run's CloudWatch file."""
    logs = pd.DataFrame(cw.get("logs", []))
    out = {}
    for col in ("requests", "retries", "condition_failed", "batch_avg", "queue_wait_p99_ms"):
        if col in logs:
            logs[col] = pd.to_numeric(logs[col], errors="coerce")
    if "condition_failed" in logs:
        out["failed_writes"] = logs["condition_failed"].sum()
        out["retries"] = logs["retries"].sum()
    if "batch_avg" in logs and logs["batch_avg"].notna().any():
        weights = logs["requests"].where(logs["batch_avg"].notna(), 0)
        out["batch_avg"] = (logs["batch_avg"].fillna(0) * weights).sum() / max(weights.sum(), 1)
        out["queue_wait_p99_ms"] = logs["queue_wait_p99_ms"].max()
    m = cw.get("metrics", {})
    out["dynamodb_throttles"] = (m.get("dynamodb_read_throttles") or 0) + (m.get("dynamodb_write_throttles") or 0)
    out["task_cpu_max_pct"] = m.get("ecs_cpu_max")
    return out


def cost_per_million(run, reqs, cw):
    """Cost of one million requests at this run's load: everything the side
    used during the run's window (the Fargate task, its load balancer and
    DynamoDB), divided by the requests sent in that window."""
    start, end = cw["window"]
    sent = int(((reqs["start"] >= start) & (reqs["start"] < end)).sum())
    sizes = cw.get("sizes", {})
    if not sent or "task_cpu" not in sizes:
        return np.nan
    m = cw["metrics"]
    hours = (end - start) / 3600
    usd = (sizes["task_cpu"] / 1024 * PRICE["fargate_vcpu_hour"] + sizes["task_memory_mb"] / 1024 * PRICE["fargate_gb_hour"]) * hours
    usd += (PRICE["alb_hour"] + (m.get("alb_lcu_avg") or 0) * PRICE["alb_lcu_hour"]) * hours
    usd += (m.get("dynamodb_read_units") or 0) * PRICE["dynamodb_read_unit"]
    usd += (m.get("dynamodb_write_units") or 0) * PRICE["dynamodb_write_unit"]
    return usd / sent * 1e6


# ---------- loading ----------


def load_requests(run):
    """Load every request of a run from its per-process files, one file per
    Locust process. The test script compresses <run>.<pid>.csv into <run>.<pid>.csv.gz
    and deletes the original, but a sync tool such as OneDrive can bring the
    deleted original back, whole or cut short. So when a process has both,
    only the .csv.gz is read."""
    files = {}
    for path in glob.glob(os.path.join(RAW, f"{glob.escape(run)}.[0-9]*.csv*")):
        m = re.fullmatch(re.escape(run) + r"\.(\d+)\.csv(\.gz)?", os.path.basename(path))
        if m and (m.group(1) not in files or m.group(2)):
            files[m.group(1)] = path
    if not files:
        return pd.DataFrame()
    df = pd.concat([pd.read_csv(f, dtype={"user": str, "result": str}) for f in files.values()], ignore_index=True)
    df["seats_left"] = pd.to_numeric(df["seats_left"], errors="coerce")
    return df


def load_state(run):
    """Load the final state of a run's objects: (id, JSON or None) pairs."""
    path = os.path.join(RAW, run + ".state.tsv")
    if not os.path.exists(path):
        return []
    state = []
    with open(path) as f:
        for line in f:
            obj, _, body = line.rstrip("\n").partition("\t")
            try:
                state.append((obj, json.loads(body)))
            except ValueError:
                state.append((obj, None))
    return state


def load_json(name):
    """Load a JSON file from the raw folder, or None if it is missing."""
    path = os.path.join(RAW, name)
    if not os.path.exists(path):
        return None
    with open(path) as f:
        return json.load(f)


def percentile(values, p):
    """The p-th percentile by nearest rank, or NaN for no values."""
    values = np.sort(np.asarray(values, dtype=float))
    if len(values) == 0:
        return np.nan
    return values[max(int(np.ceil(len(values) * p / 100)) - 1, 0)]


# ---------- cells ----------


def cells(per_run):
    """Mean and standard deviation of each metric over the runs of a cell."""
    keys = ["test", "side", "objects", "users"]
    metrics = [c for c in ("p50_ms", "p99_ms", "throughput_rps", "sell_out_ms", "failed_writes",
                           "retries", "batch_avg", "task_cpu_max_pct", "cost_per_million_usd", "errors")
               if c in per_run]
    grouped = per_run.groupby(keys)
    out = grouped.size().rename("runs").to_frame()
    for m in metrics:
        out[m] = grouped[m].mean()
        out[m + "_sd"] = grouped[m].std()
    if "check" in per_run:
        out["checks"] = grouped["check"].agg(overall)
    return out.reset_index()


def overall(checks):
    """Combine the checks of a cell's runs: "pass", the problems, or "" if
    the test has no check."""
    checks = checks.dropna()
    if checks.empty:
        return ""
    problems = sorted(set(checks) - {"pass"})
    return "; ".join(problems) if problems else "pass"


# ---------- charts ----------


def draw_all(per_cell, colors):
    """Draw one figure per test, for the tests that have results."""
    tests = set(per_cell["test"])
    if "counter" in tests:
        grid(per_cell[per_cell["test"] == "counter"], colors, "counter.png", "Test 1: counter",
             [("p99_ms", "p99 latency (ms)", True), ("throughput_rps", "Throughput (requests/s)", False)],
             "objects", {1: "1 hot counter", 1000: "1,000 counters"}, "Concurrent users")
    if "booking" in tests:
        grid(per_cell[per_cell["test"] == "booking"], colors, "booking.png", "Test 2: booking, 100 seats",
             [("p99_ms", "p99 latency (ms)", True), ("sell_out_ms", "Time to sell out (ms)", False),
              ("failed_writes", "Failed conditional writes", False)],
             "objects", {1: "1 event (high contention)", 100: "100 events (low)"}, "Concurrent users")
    if "many" in tests:
        grid(per_cell[per_cell["test"] == "many"], colors, "many.png", "Test 3: many objects",
             [("throughput_rps", "Throughput (requests/s)", False), ("cost_per_million_usd", "Cost per million requests (USD)", False)],
             "objects", {10000: "10,000 counters", 100000: "100,000 counters"}, "Concurrent users")


def grid(df, colors, filename, title, metrics, column_key, column_names, xlabel):
    """Draw a grid of line charts: one row per metric (same scale across the
    row), one column per value of column_key, one line per side, with the
    spread over runs as error bars."""
    metrics = [m for m in metrics if m[0] in df and df[m[0]].notna().any()]
    columns = sorted(df[column_key].unique())
    if not metrics:
        return
    fig, axes = plt.subplots(len(metrics), len(columns), figsize=(4.6 * len(columns), 3.2 * len(metrics)),
                             squeeze=False, sharey="row", constrained_layout=True)
    for r, (metric, ylabel, log) in enumerate(metrics):
        for c, col in enumerate(columns):
            ax = axes[r][c]
            part = df[df[column_key] == col]
            for side in sorted(part["side"].unique(), key=side_order):
                s = part[part["side"] == side].sort_values("users")
                if s[metric].notna().any():
                    ax.errorbar(s["users"], s[metric], yerr=s[metric + "_sd"].fillna(0), label=side,
                                color=colors[side], linewidth=2, marker="o", markersize=6, capsize=3, elinewidth=1)
            style(ax, ylabel if c == 0 else "", xlabel if r == len(metrics) - 1 else "", log,
                  column_names.get(col, "") if r == 0 else "", sorted(part["users"].unique()))
            if not part[metric].notna().any():
                ax.set_axis_off()
                ax.text(0.5, 0.5, "does not apply", transform=ax.transAxes, ha="center", color=MUTED, fontsize=9)
    # One legend for the figure, under the charts, so it never covers the
    # title, even on a figure with one column.
    lines = {}
    for ax in axes.flat:
        for handle, label in zip(*ax.get_legend_handles_labels()):
            lines.setdefault(label, handle)
    sides = sorted(lines, key=side_order)
    if sides:
        fig.legend([lines[s] for s in sides], sides, loc="outside lower center", ncol=len(sides), frameon=False,
                   labelcolor=TEXT)
    fig.suptitle(f"{title}\nmean of runs; bars show the standard deviation", color=TEXT, fontsize=11, x=0.01,
                 ha="left")
    fig.savefig(os.path.join(FIGURES, filename), dpi=150)
    plt.close(fig)


def style(ax, ylabel, xlabel, log, title, xticks):
    """Quiet axes: light grid, muted ticks, log x for the user counts."""
    ax.set_xscale("log")
    ax.set_xticks(xticks, [f"{x:,}" for x in xticks])
    ax.minorticks_off()
    if log:
        ax.set_yscale("log")
        plain_log_labels(ax)
    else:
        ax.set_ylim(bottom=0)
    ax.grid(True, color=GRID, linewidth=0.8)
    ax.set_axisbelow(True)
    for spine in ("top", "right"):
        ax.spines[spine].set_visible(False)
    for spine in ("left", "bottom"):
        ax.spines[spine].set_color(MUTED)
    ax.tick_params(which="both", colors=MUTED, labelsize=8)
    ax.set_ylabel(ylabel, color=TEXT, fontsize=9)
    ax.set_xlabel(xlabel, color=TEXT, fontsize=9)
    ax.set_title(title, color=TEXT, fontsize=10)


def plain_log_labels(ax):
    """Label a log y axis with plain numbers (0.5, 20, 300). When the axis
    spans less than one power of ten, ticks in between are labeled too, so it
    is never blank."""

    def label(value, _):
        """Return the label for one tick, or "" to leave it blank."""
        low, high = ax.get_ylim()
        if value <= 0 or low <= 0:
            return ""
        decades = math.log10(high / low)
        lead = round(value / 10 ** math.floor(math.log10(value) + 1e-9))
        keep = range(1, 10) if decades < 0.4 else (1, 2, 3, 5) if decades < 1 else (1,)
        return f"{value:g}" if lead in keep else ""

    ax.yaxis.set_major_formatter(FuncFormatter(label))
    ax.yaxis.set_minor_formatter(FuncFormatter(label))


def report(per_run, per_cell):
    """Print a short summary and any run that needs attention."""
    print(f"{len(per_run)} runs in {len(per_cell)} cells")
    print(f"tables: {SUMMARY}  charts: {FIGURES}")
    if "check" in per_run:
        bad = per_run[per_run["check"].notna() & (per_run["check"] != "pass")]
        for row in bad.itertuples():
            print(f"check {row.run}: {row.check}")
    if "cpu_warning" in per_run:
        for row in per_run[per_run["cpu_warning"] == 1].itertuples():
            print(f"warning {row.run}: the load machine's CPU was over 90%; its latencies are not reliable")


if __name__ == "__main__":
    main()
