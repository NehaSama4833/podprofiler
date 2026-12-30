#!/bin/sh
# How long may an idle libgomp thread spin before it sleeps? Runs sukima's
# collapsing cell (2 workers, 2 threads) at several GOMP_SPINCOUNT values.
# libgomp's own default is 300000.
#
#   PYTHON=python-with-pytorch-wheel sudo experiments/spincount.sh OUTPUT.jsonl
set -eu
cd "$(dirname "$0")/.."
: "${PYTHON:?}"
policies="spin-0:GOMP_SPINCOUNT=0"
for n in 1000 10000 30000 100000; do
	policies="$policies,spin-$n:GOMP_SPINCOUNT=$n"
done
policies="$policies,default-300000:,spin-1000000:GOMP_SPINCOUNT=1000000"
PYTHONS="libgomp=$PYTHON" CELLS=2x2 POLICIES=$policies PROFILED=yes experiments/sukima.py "$1"
