#!/bin/sh
# Integration tests on this kernel. Needs root and cgroup v2.
set -eu
cd "$(dirname "$0")/.."
sh scripts/build.sh
mkdir -p results
{
	echo "kernel: $(uname -r)"
	PODPROFILER_BIN=$PWD/build/podprofiler STRESS_BIN=$PWD/build/stress \
		build/integration.test -test.v -test.timeout 120s
} > results/test-host.log 2>&1 || { cat results/test-host.log; exit 1; }
grep -E '^(--- |PASS|FAIL)|_test.go' results/test-host.log
