#!/bin/sh
# Builds the profiler, the test workload and the test binary, all static. The
# compiled eBPF object is checked in, so clang is only needed to change it:
#   (cd internal/profiler && go generate)
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0
mkdir -p build
go build -trimpath -o build/podprofiler ./cmd/podprofiler
go test -c -tags integration -o build/integration.test ./test
gcc -O2 -Wall -static -pthread -o build/stress testdata/stress.c
