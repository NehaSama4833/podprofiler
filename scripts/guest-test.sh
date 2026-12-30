# Runs inside the VM from scripts/vm.sh.
echo "+cpu +memory +pids" > /sys/fs/cgroup/cgroup.subtree_control
{
	echo "kernel: $(uname -r)"
	PODPROFILER_BIN=/opt/podprofiler STRESS_BIN=/opt/stress /opt/integration.test -test.v -test.timeout 300s
} > /results/test-vm.log 2>&1
status=$?
grep -E '^(--- |PASS|FAIL)|_test.go|podprofiler:' /results/test-vm.log
exit $status
