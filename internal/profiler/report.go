package profiler

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Times is where a thread, or a set of threads, spent the window.
type Times struct {
	OnCPU           time.Duration `json:"on_cpu_ns"`
	Waiting         time.Duration `json:"waiting_for_cpu_ns"`
	Sleeping        time.Duration `json:"sleeping_ns"`
	Uninterruptible time.Duration `json:"uninterruptible_ns"`
	// Unknown is time before the first event of a thread that was already
	// running or runnable when the profiler attached.
	Unknown   time.Duration `json:"unknown_ns"`
	Voluntary uint64        `json:"voluntary_switches"`
	Preempted uint64        `json:"preemptions"`
	Faults    uint64        `json:"page_faults"`
}

func (t *Times) add(o Times) {
	t.OnCPU += o.OnCPU
	t.Waiting += o.Waiting
	t.Sleeping += o.Sleeping
	t.Uninterruptible += o.Uninterruptible
	t.Unknown += o.Unknown
	t.Voluntary += o.Voluntary
	t.Preempted += o.Preempted
	t.Faults += o.Faults
}

type Thread struct {
	TID    int    `json:"tid"`
	PID    int    `json:"pid"`
	Comm   string `json:"comm"`
	Exited bool   `json:"exited"`
	Times
}

// Blocked is time spent blocked, by the system call it happened in.
type Blocked struct {
	Syscall         string        `json:"syscall"`
	Uninterruptible bool          `json:"uninterruptible"`
	Time            time.Duration `json:"ns"`
	Count           uint64        `json:"count"`
}

// Bucket counts run queue waits in [Low, 2*Low), except the first, which is
// everything under 2 microseconds.
type Bucket struct {
	Low   time.Duration `json:"low_ns"`
	Count uint64        `json:"count"`
}

// Throttling is what the cgroup's own cpu.stat says about the same window.
type Throttling struct {
	Periods   uint64        `json:"periods"`
	Throttled uint64        `json:"throttled_periods"`
	Time      time.Duration `json:"throttled_ns"`
}

type Report struct {
	Cgroup     string        `json:"cgroup"`
	Duration   time.Duration `json:"duration_ns"`
	Total      Times         `json:"total"`
	Threads    []Thread      `json:"threads"`
	RunQueue   []Bucket      `json:"run_queue_waits"`
	Blocked    []Blocked     `json:"blocked"`
	Throttling *Throttling   `json:"cpu_throttling,omitempty"`
	// Dropped counts threads that did not fit in the kernel map. When it is
	// not zero the totals are too low.
	Dropped uint64 `json:"dropped_threads"`
}

func (r *Report) finish() {
	for _, t := range r.Threads {
		r.Total.add(t.Times)
	}
	slices.SortFunc(r.Threads, func(a, b Thread) int {
		return cmp.Or(cmp.Compare(b.OnCPU+b.Waiting, a.OnCPU+a.Waiting), cmp.Compare(a.TID, b.TID))
	})
	slices.SortFunc(r.Blocked, func(a, b Blocked) int { return cmp.Compare(b.Time, a.Time) })
}

// WaitQuantile is an upper bound for the q-th run queue wait: the top of the
// bucket it falls in.
func (r *Report) WaitQuantile(q float64) time.Duration {
	var total, seen uint64
	for _, b := range r.RunQueue {
		total += b.Count
	}
	for _, b := range r.RunQueue {
		seen += b.Count
		if total > 0 && float64(seen) >= q*float64(total) {
			return max(2*b.Low, 2*time.Microsecond)
		}
	}
	return 0
}

func syscallName(nr int32) string {
	if nr < 0 {
		return "(not in a system call)"
	}
	if n, ok := syscallNames[nr]; ok {
		return n
	}
	return fmt.Sprintf("syscall_%d", nr)
}
