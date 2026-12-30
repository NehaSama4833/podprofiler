#!/bin/sh
# What the profiler costs in the worst case: two threads passing one byte back
# and forth on one CPU, which is nothing but system calls and context switches.
#
#   none    no profiler
#   other   profiler running, watching an empty cgroup (its hooks still fire)
#   traced  the ping-pong itself is being profiled
#
# Needs root. Prints CSV.
set -eu
cd "$(dirname "$0")/.."
cg2=$(awk '/ - cgroup2 /{print $5; exit}' /proc/self/mountinfo)
empty=$cg2/podprofiler-empty-$$
mkdir "$empty"
trap 'rmdir "$empty"' EXIT
rounds=${ROUNDS:-200000}
echo "mode,rep,roundtrips_per_s"
for rep in $(seq "${REPS:-7}"); do
	n=$(taskset -c 0 build/stress pingpong $rounds | awk '{print $2}')
	echo "none,$rep,$n"
	build/podprofiler -cgroup "$empty" -o /dev/null -for 60s &
	p=$!
	sleep 1
	n=$(taskset -c 0 build/stress pingpong $rounds | awk '{print $2}')
	kill -INT $p
	wait $p
	echo "other,$rep,$n"
	n=$(taskset -c 0 build/podprofiler -o /dev/null -- build/stress pingpong $rounds | awk '{print $2}')
	echo "traced,$rep,$n"
done
