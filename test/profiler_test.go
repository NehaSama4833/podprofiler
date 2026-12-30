//go:build integration && linux && amd64

// These tests load the real programs into the running kernel and compare what
// they report with the kernel's own accounting. They need root and cgroup v2.
package test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/NehaSama4833/podprofiler/internal/profiler"
)

func bin(t *testing.T, env string) string {
	t.Helper()
	p := os.Getenv(env)
	if p == "" {
		t.Fatalf("%s is not set; use scripts/test.sh", env)
	}
	return p
}

// truth is what a workload thread read about itself from the kernel.
type truth struct {
	onCPU, wait time.Duration
	faults      uint64
}

func parseTruth(out string) map[int]truth {
	m := map[int]truth{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 5 && f[0] == "thread" {
			tid, _ := strconv.Atoi(f[1])
			on, _ := strconv.ParseInt(f[2], 10, 64)
			wait, _ := strconv.ParseInt(f[3], 10, 64)
			faults, _ := strconv.ParseUint(f[4], 10, 64)
			m[tid] = truth{time.Duration(on), time.Duration(wait), faults}
		}
	}
	return m
}

func readReport(t *testing.T, path string) profiler.Report {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r profiler.Report
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r.Dropped != 0 {
		t.Fatalf("dropped %d threads", r.Dropped)
	}
	return r
}

// profile runs stress under the profiler.
func profile(t *testing.T, args ...string) (profiler.Report, map[int]truth) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "report.json")
	cmd := exec.Command(bin(t, "PODPROFILER_BIN"), append([]string{"-json", "-o", out, "--", bin(t, "STRESS_BIN")}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	return readReport(t, out), parseTruth(stdout.String())
}

func thread(t *testing.T, r profiler.Report, tid int) profiler.Thread {
	t.Helper()
	for _, th := range r.Threads {
		if th.TID == tid {
			return th
		}
	}
	t.Fatalf("thread %d is not in the report", tid)
	return profiler.Thread{}
}

// close fails unless got is within 3% plus 5 ms of want. The slack covers the
// workload's last few instructions after it read its own numbers.
func closeTo(t *testing.T, what string, got, want time.Duration) {
	t.Helper()
	slack := want*3/100 + 5*time.Millisecond
	t.Logf("%s: profiler %.1f ms, kernel %.1f ms", what, ms(got), ms(want))
	if got < want-slack || got > want+slack {
		t.Errorf("%s: profiler says %v, the kernel says %v", what, got, want)
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func blocked(r profiler.Report, syscall string) (total time.Duration, count uint64) {
	for _, b := range r.Blocked {
		if b.Syscall == syscall {
			total += b.Time
			count += b.Count
		}
	}
	return
}

func TestOnCPUAndWaitingMatchSchedstat(t *testing.T) {
	// Two threads that both want CPU 0 all the time.
	r, truths := profile(t, "spin", "1000", "2", "0")
	if len(truths) != 2 {
		t.Fatalf("got %d threads of ground truth", len(truths))
	}
	for tid, k := range truths {
		th := thread(t, r, tid)
		closeTo(t, "on CPU", th.OnCPU, k.onCPU)
		closeTo(t, "waiting", th.Waiting, k.wait)
		if th.Waiting < 300*time.Millisecond || th.Preempted == 0 {
			t.Errorf("two threads on one CPU: waiting %v, preempted %d times", th.Waiting, th.Preempted)
		}
	}
	if r.WaitQuantile(0.5) == 0 {
		t.Error("no run queue waits were recorded")
	}
}

func TestAloneOnACPUBarelyWaits(t *testing.T) {
	r, truths := profile(t, "spin", "500", "1")
	for tid, k := range truths {
		th := thread(t, r, tid)
		closeTo(t, "on CPU", th.OnCPU, k.onCPU)
		closeTo(t, "waiting", th.Waiting, k.wait)
		if th.Waiting > 100*time.Millisecond {
			t.Errorf("waited %v with CPUs to spare", th.Waiting)
		}
	}
}

func TestSleepIsAttributedToTheSystemCall(t *testing.T) {
	r, truths := profile(t, "nap", "50", "10")
	for tid := range truths {
		th := thread(t, r, tid)
		if th.Sleeping < 500*time.Millisecond || th.Sleeping > 900*time.Millisecond {
			t.Errorf("50 naps of 10 ms: sleeping %v", th.Sleeping)
		}
	}
	d, n := blocked(r, "clock_nanosleep")
	t.Logf("clock_nanosleep: %.1f ms in %d sleeps", ms(d), n)
	if n < 50 || d < 500*time.Millisecond {
		t.Errorf("clock_nanosleep: %v in %d sleeps", d, n)
	}
}

func TestBlockingReadIsAttributed(t *testing.T) {
	r, _ := profile(t, "pipe", "20", "10")
	d, n := blocked(r, "read")
	t.Logf("read: %.1f ms in %d sleeps", ms(d), n)
	if n < 20 || d < 180*time.Millisecond {
		t.Errorf("20 reads that each wait 10 ms: %v in %d", d, n)
	}
}

func TestPageFaultsMatchGetrusage(t *testing.T) {
	const pages = 20000
	r, truths := profile(t, "fault", strconv.Itoa(pages))
	for tid, k := range truths {
		th := thread(t, r, tid)
		t.Logf("page faults: profiler %d, kernel %d, pages touched %d", th.Faults, k.faults, pages)
		if th.Faults < pages || th.Faults > k.faults+100 || k.faults > th.Faults+100 {
			t.Errorf("faults: profiler %d, kernel %d", th.Faults, k.faults)
		}
	}
}

// newCgroup makes a cgroup next to the ones the profiler itself creates.
func newCgroup(t *testing.T, parent string) string {
	t.Helper()
	if parent == "" {
		mounts, err := os.ReadFile("/proc/self/mountinfo")
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(mounts), "\n") {
			if strings.Contains(line, " - cgroup2 ") {
				parent = strings.Fields(line)[4]
				break
			}
		}
	}
	dir, err := os.MkdirTemp(parent, "pptest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0)
		for i := 0; i < 100 && os.Remove(dir) != nil; i++ {
			time.Sleep(10 * time.Millisecond)
		}
	})
	return dir
}

func startIn(t *testing.T, cgroup string, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	f, err := os.Open(cgroup)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command(bin(t, "STRESS_BIN"), args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(f.Fd())}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd, &out
}

// attach profiles a cgroup that already exists for the given time.
func attach(t *testing.T, cgroup, duration string, meanwhile func()) profiler.Report {
	t.Helper()
	out := filepath.Join(t.TempDir(), "report.json")
	cmd := exec.Command(bin(t, "PODPROFILER_BIN"), "-json", "-o", out, "-for", duration, "-cgroup", cgroup)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if meanwhile != nil {
		time.Sleep(700 * time.Millisecond) // loading and attaching
		meanwhile()
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	return readReport(t, out)
}

func TestThreadAlreadyAsleepIsCounted(t *testing.T) {
	dir := newCgroup(t, "")
	cmd, _ := startIn(t, dir, "nap", "1", "4000")
	defer cmd.Wait()
	time.Sleep(200 * time.Millisecond)
	r := attach(t, dir, "1s", nil)
	th := thread(t, r, cmd.Process.Pid)
	d, _ := blocked(r, "clock_nanosleep")
	t.Logf("window %.0f ms: sleeping %.0f ms, in clock_nanosleep %.0f ms", ms(r.Duration), ms(th.Sleeping), ms(d))
	if th.Sleeping < 900*time.Millisecond || d < 900*time.Millisecond || th.Comm != "stress" {
		t.Errorf("comm %q, sleeping %v, clock_nanosleep %v", th.Comm, th.Sleeping, d)
	}
}

func TestChildCgroupsAreCountedAndOthersAreNot(t *testing.T) {
	parent := newCgroup(t, "")
	child := newCgroup(t, newCgroup(t, parent))
	outside := newCgroup(t, "")
	var in, out *exec.Cmd
	r := attach(t, parent, "2s", func() {
		in, _ = startIn(t, child, "spin", "300", "1")
		out, _ = startIn(t, outside, "spin", "300", "1")
	})
	in.Wait()
	out.Wait()
	for _, th := range r.Threads {
		if th.PID == out.Process.Pid {
			t.Errorf("a process outside the cgroup is in the report: %+v", th)
		}
	}
	if r.Total.OnCPU < 280*time.Millisecond || r.Total.OnCPU > 450*time.Millisecond {
		t.Errorf("one 300 ms spinner in a grandchild cgroup: on CPU %v", r.Total.OnCPU)
	}
}

// A CPU quota keeps runnable threads off the CPU, which the profiler must see
// as waiting. Needs the cpu controller, which hybrid hosts do not have on v2.
func TestCPUQuotaShowsUpAsWaiting(t *testing.T) {
	root := newCgroup(t, "")
	controllers, _ := os.ReadFile(filepath.Join(root, "cgroup.controllers"))
	if !strings.Contains(" "+strings.TrimSpace(string(controllers))+" ", " cpu ") {
		t.Skip("no cgroup v2 cpu controller here; run this in the VM")
	}
	if err := os.WriteFile(filepath.Join(root, "cpu.max"), []byte("50000 100000"), 0); err != nil {
		t.Fatal(err)
	}
	var cmd *exec.Cmd
	var out *bytes.Buffer
	r := attach(t, root, "4s", func() {
		cmd, out = startIn(t, root, "spin", "2000", "1")
	})
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	for tid, k := range parseTruth(out.String()) {
		th := thread(t, r, tid)
		closeTo(t, "on CPU", th.OnCPU, k.onCPU)
		t.Logf("waiting: profiler %.0f ms, schedstat %.0f ms", ms(th.Waiting), ms(k.wait))
		if r.Throttling == nil || r.Throttling.Throttled == 0 {
			t.Fatalf("cpu.stat reports no throttling: %+v", r.Throttling)
		}
		t.Logf("cpu.stat: throttled %d of %d periods, %.0f ms", r.Throttling.Throttled, r.Throttling.Periods, ms(r.Throttling.Time))
		if th.Waiting < 700*time.Millisecond {
			t.Errorf("half a CPU for 2 s: waited only %v", th.Waiting)
		}
	}
}
