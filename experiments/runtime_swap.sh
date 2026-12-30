#!/bin/sh
# Is it the OpenMP runtime, or something else that differs between the builds?
#
# Takes the torch build that uses GNU libgomp and runs it twice: as it is, and
# with LLVM's libomp preloaded in its place (libomp provides libgomp's entry
# points). Nothing else changes.
#
#   PYTHON=python-with-pytorch-wheel LIBOMP=/path/to/libomp.so \
#   sudo experiments/runtime_swap.sh OUTPUT.jsonl
set -eu
cd "$(dirname "$0")/.."
: "${PYTHON:?}" "${LIBOMP:?}"
out=$1
mkdir -p build
cat > build/python-libomp <<END
#!/bin/sh
LD_PRELOAD=$LIBOMP exec $PYTHON "\$@"
END
chmod +x build/python-libomp

# Check which library PyTorch's parallel regions are bound to in each case,
# before measuring anything. The dynamic loader reports every binding.
cat > build/omp_probe.py <<END
import torch
torch.set_num_threads(2)
torch.ones(512, 512) @ torch.ones(512, 512)
END
for p in "$PYTHON" "$PWD/build/python-libomp"; do
	echo "$(basename "$p"):"
	LD_DEBUG=bindings "$p" build/omp_probe.py 2>&1 | grep "symbol .GOMP_parallel'" |
		sed -E 's/.*binding file ([^ ]*) .* to ([^ ]*) .*/  GOMP_parallel: \1 -> \2/; s#[^ ]*/site-packages/##g' | sort -u
done
[ "$out" = - ] && exit 0

PYTHONS="libgomp=$PYTHON,libgomp-swapped-for-libomp=$PWD/build/python-libomp" experiments/sukima.py "$out"
