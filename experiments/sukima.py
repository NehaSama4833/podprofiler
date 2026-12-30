#!/usr/bin/env python3
"""Why does oversubscribing threads collapse throughput in sukima?

sukima (https://github.com/NehaSama4833/sukima) measured it on 2 vCPUs and left
the mechanism open. This reruns its transformer cells pinned to 2 CPUs, with the
profiler on the whole cgroup, twice: once with OpenMP's default waiting and once
telling idle OpenMP threads to sleep instead of spinning.

sudo experiments/sukima.py OUTPUT.jsonl
  SUKIMA_DIR   a checkout of sukima          (default ../sukima)
  PYTHONS      name=python[,name=python...]  interpreters with torch and numpy
  REPS         runs per cell                 (default 3)
  CELLS        workers x threads, e.g. 2x2,4x2 (default: sukima's four)
  POLICIES     name:VAR=value,name:...       (default and passive)
  PROFILED     yes, no or both               (default both)
"""
import json
import os
import pathlib
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
PROFILER = HERE.parent / "build" / "podprofiler"
WORKLOAD_CPUS = {0, 1}
PROFILER_CPUS = "2,3"
WARMUP, MEASURE, PROFILE = 3.0, 8.0, 6.0
CELLS = [(1, 2, 16), (2, 1, 16), (2, 2, 16), (4, 2, 16)]  # workers, threads, clients
POLICIES = {"default": {}, "passive": {"OMP_WAIT_POLICY": "PASSIVE", "KMP_BLOCKTIME": "0"}}
SPIN_VARS = ["OMP_WAIT_POLICY", "KMP_BLOCKTIME", "GOMP_SPINCOUNT", "OMP_NUM_THREADS", "MKL_NUM_THREADS"]

if cells := os.environ.get("CELLS"):
    CELLS = [(int(w), int(t), 16) for w, t in (c.split("x") for c in cells.split(","))]
if policies := os.environ.get("POLICIES"):
    POLICIES = {name: dict(v.split("=", 1) for v in rest.split(";") if v)
                for name, _, rest in (p.partition(":") for p in policies.split(","))}
PROFILED = {"yes": (True,), "no": (False,), "both": (True, False)}[os.environ.get("PROFILED", "both")]


def cgroup2_mount():
    for line in open("/proc/self/mountinfo"):
        if " - cgroup2 " in line:
            return pathlib.Path(line.split()[4])
    sys.exit("no cgroup v2 mount")


def run(python, sukima, cell, env, cgroup, profile):
    def enter():
        (cgroup / "cgroup.procs").write_text(str(os.getpid()))
        os.sched_setaffinity(0, WORKLOAD_CPUS)

    command = [python, str(HERE / "sukima_one.py"), sukima, *map(str, cell), str(WARMUP), str(MEASURE)]
    proc = subprocess.Popen(command, stdout=subprocess.PIPE, text=True, env=env, preexec_fn=enter)
    report = result = None
    for line in proc.stdout:
        if line.startswith("MEASURING") and profile:
            with tempfile.NamedTemporaryFile() as out:
                subprocess.run(["taskset", "-c", PROFILER_CPUS, str(PROFILER), "-cgroup", str(cgroup),
                                "-for", f"{PROFILE}s", "-json", "-o", out.name], check=True)
                report = json.load(open(out.name))
        elif line.startswith("RESULT "):
            result = json.loads(line[7:])
    if proc.wait() != 0 or result is None:
        sys.exit(f"{command} failed")
    return proc.pid, result, report


def summary(parent, report):
    total = report["total"]
    sides = {"clients": [0, 0], "workers": [0, 0]}
    for t in report["threads"]:
        side = sides["clients" if t["pid"] == parent else "workers"]
        side[0] += t["on_cpu_ns"]
        side[1] += t["waiting_for_cpu_ns"]
    return {
        "window_s": report["duration_ns"] / 1e9,
        "threads": len(report["threads"]),
        "dropped": report["dropped_threads"],
        **{k.removesuffix("_ns") + "_s": v / 1e9 for k, v in total.items() if k.endswith("_ns")},
        "voluntary_switches": total["voluntary_switches"],
        "preemptions": total["preemptions"],
        "by_side_s": {k: {"on_cpu": v[0] / 1e9, "waiting": v[1] / 1e9} for k, v in sides.items()},
        "blocked": report["blocked"][:6],
        "run_queue_waits": report["run_queue_waits"],
    }


def main():
    out = pathlib.Path(sys.argv[1])
    sukima = os.environ.get("SUKIMA_DIR", str(HERE.parent.parent / "sukima"))
    pythons = dict(p.split("=", 1) for p in os.environ.get("PYTHONS", f"default={sys.executable}").split(","))
    cgroup = cgroup2_mount() / "podprofiler-sukima"
    cgroup.mkdir(exist_ok=True)
    try:
        with out.open("w") as f:
            for rep in range(1, int(os.environ.get("REPS", "3")) + 1):
                for runtime, python in pythons.items():
                    for cell in CELLS:
                        for policy, extra in POLICIES.items():
                            env = {k: v for k, v in os.environ.items() if k not in SPIN_VARS} | extra
                            # Without the profiler too, to see what it costs here.
                            for profiled in PROFILED:
                                parent, result, report = run(python, sukima, cell, env, cgroup, profiled)
                                row = {"rep": rep, "runtime": runtime, "workers": cell[0], "threads": cell[1],
                                       "clients": cell[2], "policy": policy, "profiled": profiled, **result}
                                if report:
                                    row["profile"] = summary(parent, report)
                                f.write(json.dumps(row) + "\n")
                                f.flush()
                                print(f"rep {rep} {runtime:5s} {cell[0]}x{cell[1]} {policy:7s} profiled={profiled!s:5s} "
                                      f"{result['rps']:7.1f} req/s  p99 {result['p99_ms']:8.1f} ms", flush=True)
    finally:
        cgroup.rmdir()


if __name__ == "__main__":
    main()
