# podprofiler

Shows where the threads of a Linux cgroup (a container, a Kubernetes pod) spend their time: on a CPU, waiting for one, asleep and in which system call, or in uninterruptible sleep. It is a few eBPF programs on scheduler tracepoints and a Go loader. No polling of `/proc` and no sampling.

I built it to answer a question I left open in [sukima](https://github.com/NehaSama4833/sukima): why did throughput collapse when a model server had more threads than CPUs?

## The answer

It is GNU's OpenMP runtime, `libgomp`, spinning. Two worker processes with two PyTorch threads each, on two CPUs:

| OpenMP runtime, idle threads | req/s | p99 | CPU per request | switches by choice per second |
|---|---|---|---|---|
| `libgomp`, default (spin, then sleep) | **5** | 3080 ms | 381 ms | 22 |
| `libgomp`, sleep (`OMP_WAIT_POLICY=PASSIVE`) | 248 | 72 ms | 8.0 ms | 24,696 |
| `libomp`, default | 307 | 175 ms | 6.6 ms | 1,701 |
| `libomp`, sleep | 244 | 74 ms | 8.1 ms | 25,579 |

sukima measured 10 req/s for this cell against 480 with one thread per worker, on its machine. Here it is 5 against 380.

A forward pass is many small parallel regions. A thread that finishes its share of one waits for the others. `libgomp` waits by spinning, up to 300,000 iterations, before it sleeps. If the thread it is waiting for is not running, because another spinning thread has its CPU, the spin goes on until the scheduler takes the CPU away. The profile of the bad case shows exactly that: both CPUs busy the whole time, almost no thread ever going to sleep by itself, and 71% of waits for a CPU lasting 2 to 4 ms, about one time slice.

`libgomp` does shorten the spin when there are too many threads, but it only counts the threads of its own process ([`wait.h`](https://github.com/gcc-mirror/gcc/blob/releases/gcc-13/libgomp/config/linux/wait.h)). Each worker has two threads and sees two CPUs, so it never notices the other worker.

Two checks on that explanation:

**Only the runtime changed.** The same PyTorch build, with LLVM's `libomp` preloaded in place of `libgomp`:

| workers x threads | `libgomp` req/s | `libomp` preloaded req/s |
|---|---|---|
| 1 x 2 | 300 | 304 |
| 2 x 1 | 378 | 367 |
| 2 x 2 | 5 | 297 |
| 4 x 2 | 7 | 189 |

`results/runtime-swap-binding.txt` shows the calls really do move to the other library.

**The spin length matters.** Same cell, different `GOMP_SPINCOUNT`:

| `GOMP_SPINCOUNT` | req/s, median of 3 (range) | CPU per request |
|---|---|---|
| 0 | 244 (234 to 244) | 8.0 ms |
| 1,000 | 205 (204 to 206) | 9.7 ms |
| 10,000 | 82 (81 to 102) | 24 ms |
| 30,000 | 36 (36 to 85) | 55 ms |
| 100,000 | 13 (13 to 39) | 154 ms |
| 300,000 (default) | 5 (5 to 5) | 381 ms |
| 1,000,000 | 61 (5 to 90) | 33 ms |

The last row does not follow the others and I do not know why. This regime is unstable: a run is usually stuck at 5 req/s, but some get partly out of it (one of fifteen default runs reached 54).

So with `libgomp` and more threads than CPUs, set `OMP_WAIT_POLICY=PASSIVE`. Better still, keep workers times threads within the CPUs: two workers with one thread each did best of everything, at 380 req/s. Sleeping is not free either. A single worker with both CPUs to itself does about 310 req/s spinning and 220 sleeping.

A library with its own thread pool can do the same thing. An older PyTorch build (2.6.0) on OpenBLAS did 5.8 req/s with two workers even with `torch.set_num_threads(1)`, and 7.8 with one worker and two threads. With `OPENBLAS_NUM_THREADS=1` the same two cells did 328 and 172 (`results/openblas-check.jsonl`, one run each).

All cells are in `results/sukima-tables.md`.

## Try it

```sh
sh scripts/build.sh
sudo build/podprofiler -for 10s -cgroup /sys/fs/cgroup/YOUR/POD
sudo build/podprofiler -- python3 serve.py
sudo build/podprofiler -json -o report.json -- build/stress spin 2000 4
```

It needs root, cgroup v2, a kernel with BTF and x86_64. The compiled eBPF object is checked in, so clang is only needed to change it.

The text report for the bad case above, cut short (`results/sample-collapse.txt`). Two workers, two busy threads each, and each of those four spends half its time on a CPU and half waiting for one:

```
/sys/fs/cgroup/unified/serving  6.00s  61 threads

where thread time went
  on a CPU                12.006s    3.3%
  waiting for a CPU       12.088s    3.3%
  sleeping               339.993s   93.4%
  uninterruptible          0.000s    0.0%
  unknown                  0.007s    0.0%

context switches    136 voluntary, 4074 preempted
page faults         28
run queue waits     p50 < 4.096ms, p99 < 4.096ms

blocked, by system call
    225.955s       80 times  futex
     96.043s       46 times  poll
      6.003s        4 times  read
      6.003s        1 times  clock_nanosleep
      5.988s       60 times  write

busiest threads
      TID     PID COMM                on CPU   waiting  sleeping   faults
    20097   20089 python              3.033s    2.970s    0.000s        0
    20088   20088 python              2.967s    3.036s    0.000s        2
    20095   20088 python              3.030s    2.971s    0.000s        0
    20089   20089 python              2.964s    3.036s    0.000s        2
```

## Running the experiment again

On a machine with 4 or more CPUs, as root, with a checkout of sukima next to this one:

```sh
sh scripts/build.sh
PYTHONS="libomp=/path/to/python,libgomp=/path/to/other/python" experiments/sukima.py results/sukima.jsonl
PYTHON=/path/to/other/python LIBOMP=/path/to/libomp.so experiments/runtime_swap.sh results/runtime-swap.jsonl
PYTHON=/path/to/other/python experiments/spincount.sh results/spincount.jsonl
experiments/summarize.py results/sukima.jsonl
```

The runs here used PyTorch 2.15.0 twice: the conda-forge CPU build, which uses `libomp`, and the wheel from PyPI, which uses `libgomp`. Python 3.12, kernel 6.18, the workload held to 2 CPUs and the profiler to the other 2.

## How it works

- `sched_switch` charges the outgoing thread for its time on the CPU and the incoming one for its time waiting. `sched_wakeup` moves a sleeper to "waiting" and charges the sleep to a system call. `page_fault_user` counts faults.
- A thread belongs if its cgroup, or a parent of it, is the one asked for. The kernel side walks up the tree, so child cgroups are included.
- The system call a thread sleeps in is read from its saved registers at the moment it goes to sleep, not by hooking every call.
- Threads already asleep when the profiler attaches are added from `/proc`.
- CPU quota throttling is read from the cgroup's `cpu.stat`.

## Is it right?

The tests compare it with the kernel's own accounting, on workloads with a known shape (`testdata/stress.c`). From a run in a VM on kernel 6.8 (`results/test-vm.log`):

| what | profiler | kernel |
|---|---|---|
| two threads pinned to one CPU, time on it | 508.5 and 509.1 ms | 504.2 and 503.6 ms (`schedstat`) |
| the same, time waiting | 510.9 and 511.6 ms | 508.1 and 507.6 ms |
| page faults for 20,000 new pages | 20,030 | 20,032 (`getrusage`) |
| under a CPU quota, time on CPU | 1033 ms | 1029 ms |
| under a CPU quota, time waiting | 993 ms | 995 ms |

```sh
sudo scripts/test.sh                              # on this kernel
scripts/vm.sh scripts/guest-test.sh results       # in a throwaway VM
```

## What it costs

The worst case is two threads passing one byte back and forth on one CPU, which is nothing but context switches. Medians of 11 runs (`results/overhead.csv`):

| | round trips/s | extra per round trip |
|---|---|---|
| no profiler | 445,947 | |
| profiler watching a different cgroup | 404,041 (-9.4%) | 0.23 µs |
| being profiled | 379,550 (-14.9%) | 0.39 µs |

On the model serving cells, throughput with and without the profiler was within 2%. The exception is `libgomp` with 4 workers, which is unstable on its own: 6 to 29 req/s without the profiler, 5 to 55 with it.

## What I got wrong first

- **Hooking every system call.** To know which call a thread slept in, I traced every entry and exit. It cost 22%, even for processes that were not being profiled. Reading the number from the saved registers only when a thread goes to sleep removed that (`results/overhead-syscall-hooks.csv` is the old measurement).
- **Expensive filtering.** Every context switch on the machine runs the cgroup check. Reading kernel structures through helper calls made "watching something else" cost 21%. Loading them directly brought it to 9%.
- **A comparison that changed two things.** My first `libgomp` build of PyTorch also used a different maths library, OpenBLAS, whose own threads spin. It collapsed everywhere and told me nothing about OpenMP.

## Limits

- x86_64 only, root only, and it must run in the host's PID namespace.
- Up to 16,384 threads and 8 levels of child cgroups.
- A thread id reused within the window is counted as one thread.
- A thread already running or waiting when it attaches has "unknown" time until its first event.
- No per device I/O latency and no stack traces.
- The serving numbers come from one cloud VM, one small transformer and 16 clients that each wait for a reply before sending again. The effect should carry over, the numbers will not.

## Reading

- [runqlat](https://github.com/iovisor/bcc/blob/master/libbpf-tools/runqlat.bpf.c) from BCC, the run queue part follows its approach
- [Scheduler statistics](https://docs.kernel.org/scheduler/sched-stats.html) and [CFS bandwidth control](https://docs.kernel.org/scheduler/sched-bwc.html)
- [cilium/ebpf](https://github.com/cilium/ebpf)
- [`GOMP_SPINCOUNT`](https://gcc.gnu.org/onlinedocs/libgomp/GOMP_005fSPINCOUNT.html)
