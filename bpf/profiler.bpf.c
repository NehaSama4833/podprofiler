// SPDX-License-Identifier: MIT OR GPL-2.0
//
// Accounts for where the time of every thread in one cgroup goes: on a CPU,
// runnable but waiting for one, sleeping, or in uninterruptible sleep. It hooks
// scheduler and page fault tracepoints.
//
// The run queue part follows the approach of runqlat from BCC's libbpf-tools:
// stamp a thread when it becomes runnable, subtract when it is switched in.

//go:build ignore

#include <linux/bpf.h>
#include <stdbool.h>
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>
#include <bpf/bpf_core_read.h>

char LICENSE[] SEC("license") = "Dual MIT/GPL";

// Only the fields used here. CO-RE finds their real offsets in the running
// kernel's BTF when the program is loaded.
struct kernfs_node {
	__u64 id;
} __attribute__((preserve_access_index));

struct cgroup;

struct cgroup_subsys_state {
	struct cgroup *cgroup; // the cgroup this state belongs to
	struct cgroup_subsys_state *parent;
} __attribute__((preserve_access_index));

struct cgroup {
	struct cgroup_subsys_state self;
	struct kernfs_node *kn;
} __attribute__((preserve_access_index));

struct css_set {
	struct cgroup *dfl_cgrp;
} __attribute__((preserve_access_index));

struct task_struct {
	int pid;
	int tgid;
	char comm[16];
	struct css_set *cgroups;
} __attribute__((preserve_access_index));

struct pt_regs {
	unsigned long orig_ax;
} __attribute__((preserve_access_index));

#define TASK_UNINTERRUPTIBLE 0x2
#define TASK_GONE 0xb0 // exit_state bits and TASK_DEAD

#define MAX_DEPTH 8
#define SLOTS 32

enum state {
	UNKNOWN,
	ON_CPU,
	RUNNABLE,
	SLEEPING,
	UNINTERRUPTIBLE,
	EXITED,
	STATES,
};

struct thread {
	__u64 since; // when the current state began
	__u64 ns[STATES];
	__u64 voluntary; // switched out because it blocked
	__u64 preempted; // switched out while it still wanted to run
	__u64 faults;
	__u32 tgid;
	__u32 state;
	__s32 blocked_in; // the system call it went to sleep in, or -1
	char comm[16];
};

struct blocked_key {
	__s32 syscall;
	__u32 state;
};

struct blocked_value {
	__u64 ns;
	__u64 count;
};

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 16384);
	__type(key, __u32);
	__type(value, struct thread);
} threads SEC(".maps");

// Run queue waits: slot i counts waits of [2^i, 2^(i+1)) microseconds.
struct {
	__uint(type, BPF_MAP_TYPE_ARRAY);
	__uint(max_entries, SLOTS);
	__type(key, __u32);
	__type(value, __u64);
} runq_hist SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 1024);
	__type(key, struct blocked_key);
	__type(value, struct blocked_value);
} blocked SEC(".maps");

// Set by the loader: the inode number of the cgroup's directory.
const volatile __u64 target_cgroup = 0;

// Threads that could not be tracked because the map was full.
__u64 dropped = 0;

// Direct loads through BTF pointers: this runs for every task on the machine
// that is not being tracked, so it has to be cheap.
static __always_inline int in_target(struct task_struct *t)
{
	struct cgroup *c = t->cgroups->dfl_cgrp;

	for (int i = 0; i < MAX_DEPTH && c; i++) {
		if (c->kn->id == target_cgroup)
			return 1;
		struct cgroup_subsys_state *parent = c->self.parent;
		c = parent ? parent->cgroup : 0;
	}
	return 0;
}

// The thread's record, creating it if the thread belongs to the cgroup.
static __always_inline struct thread *track(struct task_struct *t)
{
	__u32 tid = BPF_CORE_READ(t, pid);
	struct thread *th;

	if (!tid)
		return 0;
	th = bpf_map_lookup_elem(&threads, &tid);
	if (th)
		return th;
	if (!in_target(t))
		return 0;

	struct thread new = {
		.since = bpf_ktime_get_ns(),
		.tgid = BPF_CORE_READ(t, tgid),
		.blocked_in = -1,
	};
	BPF_CORE_READ_STR_INTO(&new.comm, t, comm);
	bpf_map_update_elem(&threads, &tid, &new, BPF_NOEXIST);
	th = bpf_map_lookup_elem(&threads, &tid);
	if (!th)
		__sync_fetch_and_add(&dropped, 1);
	return th;
}

// Charges the time since th->since to its current state and starts a new one.
static __always_inline __u64 move_to(struct thread *th, __u32 next, __u64 now)
{
	__u64 delta = now > th->since ? now - th->since : 0;
	__u32 cur = th->state;

	if (cur < STATES)
		th->ns[cur] += delta;
	th->state = next;
	th->since = now;
	return delta;
}

static __always_inline void record_wait(__u64 ns)
{
	__u64 us = ns / 1000;
	__u32 slot = 0;

	while (us > 1 && slot < SLOTS - 1) {
		us >>= 1;
		slot++;
	}
	__u64 *count = bpf_map_lookup_elem(&runq_hist, &slot);
	if (count)
		__sync_fetch_and_add(count, 1);
}

static __always_inline void record_blocked(__s32 syscall, __u32 state, __u64 ns)
{
	struct blocked_key key = { .syscall = syscall, .state = state };
	struct blocked_value *v = bpf_map_lookup_elem(&blocked, &key);

	if (!v) {
		struct blocked_value zero = {};
		bpf_map_update_elem(&blocked, &key, &zero, BPF_NOEXIST);
		v = bpf_map_lookup_elem(&blocked, &key);
		if (!v)
			return;
	}
	__sync_fetch_and_add(&v->ns, ns);
	__sync_fetch_and_add(&v->count, 1);
}

// The number of the system call a thread is inside, or -1 if it entered the
// kernel some other way, such as a page fault. It is read from the registers
// saved on entry, which costs nothing until a thread actually goes to sleep.
static __always_inline __s32 current_syscall(struct task_struct *t)
{
	struct pt_regs *regs = (struct pt_regs *)bpf_task_pt_regs(t);

	return (__s32)BPF_CORE_READ(regs, orig_ax);
}

SEC("tp_btf/sched_switch")
int BPF_PROG(on_switch, bool preempt, struct task_struct *prev, struct task_struct *next, unsigned int prev_state)
{
	__u64 now = bpf_ktime_get_ns();
	struct thread *th = track(prev);

	if (th) {
		__u32 to;
		// A preempted task stays runnable whatever state it was about to enter.
		if (prev_state & TASK_GONE)
			to = EXITED;
		else if (preempt || prev_state == 0)
			to = RUNNABLE;
		else if (prev_state & TASK_UNINTERRUPTIBLE)
			to = UNINTERRUPTIBLE;
		else
			to = SLEEPING;
		// A record created just now was, until this moment, on the CPU.
		if (th->state == UNKNOWN)
			th->state = ON_CPU;
		if (to == RUNNABLE) {
			th->preempted++;
		} else if (to != EXITED) {
			th->voluntary++;
			th->blocked_in = current_syscall(prev);
		}
		move_to(th, to, now);
		// The name changes on exec, so take it again.
		BPF_CORE_READ_STR_INTO(&th->comm, prev, comm);
	}

	th = track(next);
	if (th) {
		int waited = th->state == RUNNABLE;
		__u64 delta = move_to(th, ON_CPU, now);
		if (waited)
			record_wait(delta);
	}
	return 0;
}

static __always_inline int wake(struct task_struct *p)
{
	struct thread *th = track(p);

	if (!th || th->state == ON_CPU || th->state == RUNNABLE)
		return 0;
	__u32 from = th->state;
	__u64 delta = move_to(th, RUNNABLE, bpf_ktime_get_ns());
	if (from == SLEEPING || from == UNINTERRUPTIBLE)
		record_blocked(th->blocked_in, from, delta);
	return 0;
}

SEC("tp_btf/sched_wakeup")
int BPF_PROG(on_wakeup, struct task_struct *p)
{
	return wake(p);
}

SEC("tp_btf/sched_wakeup_new")
int BPF_PROG(on_wakeup_new, struct task_struct *p)
{
	return wake(p);
}

SEC("tp_btf/page_fault_user")
int BPF_PROG(on_page_fault, unsigned long address)
{
	__u32 tid = (__u32)bpf_get_current_pid_tgid();
	struct thread *th = bpf_map_lookup_elem(&threads, &tid);

	if (th)
		th->faults++;
	return 0;
}
