//go:build linux && amd64

// Package profiler loads the eBPF programs and turns their maps into a Report.
package profiler

//go:generate go run github.com/cilium/ebpf/cmd/bpf2go -strip llvm-strip-18 -target amd64 bpf ../../bpf/profiler.bpf.c -- -O2 -g -Wall -I/usr/include/x86_64-linux-gnu

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/rlimit"
	"golang.org/x/sys/unix"
)

// Thread states, as in bpf/profiler.bpf.c.
const (
	stateUnknown = iota
	stateOnCPU
	stateRunnable
	stateSleeping
	stateUninterruptible
	stateExited
)

// The inode of the initial PID namespace (PROC_PID_INIT_INO).
const initPIDNamespace = 0xEFFFFFFC

type Profiler struct {
	cgroup   string
	objs     bpfObjects
	links    []link.Link
	start    uint64 // CLOCK_MONOTONIC, the clock bpf_ktime_get_ns reads
	throttle *Throttling
}

// Attach starts profiling the threads in a cgroup v2 directory and its
// children. It needs root.
func Attach(cgroup string) (*Profiler, error) {
	var fsys unix.Statfs_t
	if err := unix.Statfs(cgroup, &fsys); err != nil {
		return nil, fmt.Errorf("%s: %w", cgroup, err)
	}
	if fsys.Type != unix.CGROUP2_SUPER_MAGIC {
		return nil, fmt.Errorf("%s is not a cgroup v2 directory", cgroup)
	}
	var st, ns unix.Stat_t
	if err := unix.Stat(cgroup, &st); err != nil {
		return nil, err
	}
	// The kernel reports thread ids of the initial namespace, and seeding reads
	// ids from this process's view. The two must be the same.
	if err := unix.Stat("/proc/self/ns/pid", &ns); err != nil {
		return nil, err
	}
	if ns.Ino != initPIDNamespace {
		return nil, errors.New("run this in the host's PID namespace, not inside a container")
	}

	if err := rlimit.RemoveMemlock(); err != nil {
		return nil, err
	}
	spec, err := loadBpf()
	if err != nil {
		return nil, err
	}
	if err := spec.Variables["target_cgroup"].Set(st.Ino); err != nil {
		return nil, err
	}
	p := &Profiler{cgroup: cgroup}
	if err := spec.LoadAndAssign(&p.objs, nil); err != nil {
		var ve *ebpf.VerifierError
		if errors.As(err, &ve) {
			return nil, fmt.Errorf("the kernel rejected the program:\n%+v", ve)
		}
		return nil, fmt.Errorf("loading the eBPF programs: %w", err)
	}
	p.throttle = readThrottling(cgroup)
	o := &p.objs
	// sched_switch goes last, so no thread is charged before the rest is ready.
	for _, prog := range []*ebpf.Program{o.OnPageFault, o.OnWakeup, o.OnWakeupNew, o.OnSwitch} {
		l, err := link.AttachTracing(link.TracingOptions{Program: prog})
		if err != nil {
			p.Close()
			return nil, fmt.Errorf("attaching %s: %w", prog, err)
		}
		p.links = append(p.links, l)
	}
	p.start = monotonic()
	if err := p.seed(); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (p *Profiler) Close() {
	p.detach()
	p.objs.Close()
}

func (p *Profiler) detach() {
	for _, l := range p.links {
		l.Close()
	}
	p.links = nil
}

// seed adds the threads that already exist, so that one which sleeps through
// the whole window is still counted.
func (p *Profiler) seed() error {
	return filepath.WalkDir(p.cgroup, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "cgroup.threads" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, field := range strings.Fields(string(data)) {
			tid, err := strconv.ParseUint(field, 10, 32)
			if err != nil {
				return err
			}
			t, ok := readTask(int(tid))
			if !ok {
				continue // it exited meanwhile
			}
			t.Since = p.start
			// If an event already made a record, the kernel's is better.
			if err := p.objs.Threads.Update(uint32(tid), t, ebpf.UpdateNoExist); err != nil && !errors.Is(err, ebpf.ErrKeyExist) {
				return err
			}
		}
		return nil
	})
}

func readTask(tid int) (bpfThread, bool) {
	t := bpfThread{BlockedIn: -1}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", tid))
	if err != nil {
		return t, false
	}
	// "tid (comm) state ...": comm may hold spaces and parentheses.
	open, close := strings.IndexByte(string(stat), '('), strings.LastIndexByte(string(stat), ')')
	if open < 0 || close < open || close+2 >= len(stat) {
		return t, false
	}
	for i, c := range []byte(string(stat)[open+1 : close]) {
		if i < len(t.Comm)-1 {
			t.Comm[i] = int8(c)
		}
	}
	switch stat[close+2] {
	case 'S':
		t.State = stateSleeping
	case 'D':
		t.State = stateUninterruptible
	default:
		t.State = stateUnknown
	}
	status, err := os.Open(fmt.Sprintf("/proc/%d/status", tid))
	if err != nil {
		return t, false
	}
	defer status.Close()
	for s := bufio.NewScanner(status); s.Scan(); {
		if v, ok := strings.CutPrefix(s.Text(), "Tgid:"); ok {
			n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 32)
			t.Tgid = uint32(n)
		}
	}
	// For a blocked thread this starts with the system call number.
	if call, err := os.ReadFile(fmt.Sprintf("/proc/%d/syscall", tid)); err == nil {
		if f := strings.Fields(string(call)); len(f) > 1 {
			if nr, err := strconv.ParseInt(f[0], 10, 32); err == nil {
				t.BlockedIn = int32(nr)
			}
		}
	}
	return t, true
}

// Stop detaches the programs and reports the window since Attach.
func (p *Profiler) Stop() (*Report, error) {
	now := monotonic()
	p.detach()
	r := &Report{Cgroup: p.cgroup, Duration: time.Duration(now - p.start)}

	blocked := map[bpfBlockedKey]bpfBlockedValue{}
	var key bpfBlockedKey
	var value bpfBlockedValue
	it := p.objs.Blocked.Iterate()
	for it.Next(&key, &value) {
		blocked[key] = value
	}
	if err := it.Err(); err != nil {
		return nil, err
	}

	var tid uint32
	var t bpfThread
	it = p.objs.Threads.Iterate()
	for it.Next(&tid, &t) {
		// The state a thread is in now has not been charged yet.
		if t.State != stateExited && now > t.Since {
			open := now - t.Since
			t.Ns[t.State] += open
			if t.State == stateSleeping || t.State == stateUninterruptible {
				k := bpfBlockedKey{Syscall: t.BlockedIn, State: t.State}
				v := blocked[k]
				v.Ns += open
				v.Count++
				blocked[k] = v
			}
		}
		r.Threads = append(r.Threads, Thread{
			TID: int(tid), PID: int(t.Tgid), Comm: cString(t.Comm[:]), Exited: t.State == stateExited,
			Times: Times{
				OnCPU:           time.Duration(t.Ns[stateOnCPU]),
				Waiting:         time.Duration(t.Ns[stateRunnable]),
				Sleeping:        time.Duration(t.Ns[stateSleeping]),
				Uninterruptible: time.Duration(t.Ns[stateUninterruptible]),
				Unknown:         time.Duration(t.Ns[stateUnknown]),
				Voluntary:       t.Voluntary, Preempted: t.Preempted, Faults: t.Faults,
			},
		})
	}
	if err := it.Err(); err != nil {
		return nil, err
	}

	for k, v := range blocked {
		r.Blocked = append(r.Blocked, Blocked{
			Syscall: syscallName(k.Syscall), Uninterruptible: k.State == stateUninterruptible,
			Time: time.Duration(v.Ns), Count: v.Count,
		})
	}
	for slot := uint32(0); slot < p.objs.RunqHist.MaxEntries(); slot++ {
		var n uint64
		if err := p.objs.RunqHist.Lookup(slot, &n); err != nil {
			return nil, err
		}
		if n > 0 {
			low := time.Duration(0)
			if slot > 0 {
				low = time.Duration(1<<slot) * time.Microsecond
			}
			r.RunQueue = append(r.RunQueue, Bucket{Low: low, Count: n})
		}
	}
	if err := p.objs.Dropped.Get(&r.Dropped); err != nil {
		return nil, err
	}
	if after := readThrottling(p.cgroup); after != nil && p.throttle != nil {
		r.Throttling = &Throttling{
			Periods: after.Periods - p.throttle.Periods, Throttled: after.Throttled - p.throttle.Throttled,
			Time: after.Time - p.throttle.Time,
		}
	}
	r.finish()
	return r, nil
}

// readThrottling returns nil when the cgroup has no CPU controller.
func readThrottling(cgroup string) *Throttling {
	data, err := os.ReadFile(filepath.Join(cgroup, "cpu.stat"))
	if err != nil {
		return nil
	}
	var t Throttling
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		k, v, _ := strings.Cut(line, " ")
		n, _ := strconv.ParseUint(v, 10, 64)
		switch k {
		case "nr_periods":
			t.Periods, found = n, true
		case "nr_throttled":
			t.Throttled = n
		case "throttled_usec":
			t.Time = time.Duration(n) * time.Microsecond
		}
	}
	if !found {
		return nil
	}
	return &t
}

func monotonic() uint64 {
	var ts unix.Timespec
	// CLOCK_MONOTONIC cannot fail with a valid pointer.
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	return uint64(ts.Nano())
}

func cString(b []int8) string {
	var s []byte
	for _, c := range b {
		if c == 0 {
			break
		}
		s = append(s, byte(c))
	}
	return string(s)
}
