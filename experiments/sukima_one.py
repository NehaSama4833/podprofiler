#!/usr/bin/env python3
"""Run one cell of sukima's benchmark and say when the measured window starts.

sukima_one.py SUKIMA_DIR WORKERS THREADS CLIENTS WARMUP_S MEASURE_S

sukima's own code does the serving. The only change is that its single long
sleep is split, so the runner knows when warmup has ended.
"""
import json
import sys
import time


def main():
    sukima, workers, threads, clients = sys.argv[1], *map(int, sys.argv[2:5])
    warmup, measure = map(float, sys.argv[5:7])
    sys.path.insert(0, sukima + "/src")
    from sukima import serving

    real_sleep = time.sleep

    def sleep(seconds):
        if seconds == warmup + measure:
            real_sleep(warmup)
            print("MEASURING", flush=True)
            real_sleep(measure)
        else:
            real_sleep(seconds)

    time.sleep = sleep
    model = next(n for n in serving.SHAPES if n.startswith("transformer"))
    result = serving.run(model, workers, threads, clients, duration=measure, warmup=warmup)
    print("RESULT " + json.dumps(result), flush=True)


if __name__ == "__main__":  # worker processes import this file again
    main()
