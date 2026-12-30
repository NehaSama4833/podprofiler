//go:build linux && amd64

// Command podprofiler shows where the threads of one cgroup spend their time.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/NehaSama4833/podprofiler/internal/profiler"
)

const usage = `usage:
  podprofiler [flags] -cgroup DIR           profile a running cgroup
  podprofiler [flags] -- COMMAND [ARG...]   run a command in a new cgroup and profile it

Needs root and cgroup v2.
`

func main() {
	cgroup := flag.String("cgroup", "", "cgroup v2 directory to profile")
	limit := flag.Duration("for", 0, "how long to profile (default: until the command exits, or Ctrl-C)")
	asJSON := flag.Bool("json", false, "write the full report as JSON")
	out := flag.String("o", "", "write the report here instead of stdout")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, usage)
		flag.PrintDefaults()
	}
	flag.Parse()
	if (*cgroup == "") == (flag.NArg() == 0) {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*cgroup, flag.Args(), *limit, *asJSON, *out); err != nil {
		fmt.Fprintln(os.Stderr, "podprofiler:", err)
		os.Exit(1)
	}
}

func run(cgroup string, command []string, limit time.Duration, asJSON bool, out string) error {
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM)

	var cmd *exec.Cmd
	if len(command) > 0 {
		dir, err := newCgroup()
		if err != nil {
			return err
		}
		defer removeCgroup(dir)
		cgroup = dir
	}
	// Attach before starting the command, so that nothing it does is missed.
	p, err := profiler.Attach(cgroup)
	if err != nil {
		return err
	}
	defer p.Close()

	exited := make(chan error, 1)
	if len(command) > 0 {
		fd, err := os.Open(cgroup)
		if err != nil {
			return err
		}
		defer fd.Close()
		cmd = exec.Command(command[0], command[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(fd.Fd()), Pdeathsig: syscall.SIGKILL}
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { exited <- cmd.Wait() }()
	}

	var deadline <-chan time.Time
	if limit > 0 {
		deadline = time.After(limit)
	}
	var cmdErr error
	running := cmd != nil
	select {
	case cmdErr = <-exited:
		running = false
	case <-deadline:
	case <-interrupted:
	}
	report, err := p.Stop()
	if running {
		// Everything in the cgroup, not only the process that was started.
		if err := os.WriteFile(filepath.Join(cgroup, "cgroup.kill"), []byte("1"), 0); err != nil {
			_ = cmd.Process.Kill()
		}
		<-exited
	}
	if err != nil {
		return err
	}

	w := io.Writer(os.Stdout)
	if out != "" {
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", " ")
		if err := enc.Encode(report); err != nil {
			return err
		}
	} else {
		print(w, report)
	}
	if cmdErr != nil {
		return fmt.Errorf("the command failed: %w", cmdErr)
	}
	return nil
}

func newCgroup() (string, error) {
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(mounts), "\n") {
		fields := strings.Fields(line)
		if before, after, ok := strings.Cut(line, " - "); ok && strings.HasPrefix(after, "cgroup2 ") && before != "" {
			dir := filepath.Join(fields[4], fmt.Sprintf("podprofiler-%d", os.Getpid()))
			if err := os.Mkdir(dir, 0o755); err != nil {
				return "", err
			}
			return dir, nil
		}
	}
	return "", errors.New("no cgroup v2 mount")
}

func removeCgroup(dir string) {
	var err error
	// The directory stays busy for a moment after the last process has gone.
	for i := 0; i < 100; i++ {
		if err = os.Remove(dir); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "podprofiler: leaving", dir, "behind:", err)
}

func print(w io.Writer, r *profiler.Report) {
	t := r.Total
	sum := t.OnCPU + t.Waiting + t.Sleeping + t.Uninterruptible + t.Unknown
	fmt.Fprintf(w, "%s  %.2fs  %d threads\n\nwhere thread time went\n", r.Cgroup, r.Duration.Seconds(), len(r.Threads))
	row := func(name string, d time.Duration) {
		fmt.Fprintf(w, "  %-20s %9.3fs  %5.1f%%\n", name, d.Seconds(), 100*float64(d)/float64(max(sum, 1)))
	}
	row("on a CPU", t.OnCPU)
	row("waiting for a CPU", t.Waiting)
	row("sleeping", t.Sleeping)
	row("uninterruptible", t.Uninterruptible)
	if t.Unknown > 0 {
		row("unknown", t.Unknown)
	}
	fmt.Fprintf(w, "\ncontext switches    %d voluntary, %d preempted\npage faults         %d\n", t.Voluntary, t.Preempted, t.Faults)
	fmt.Fprintf(w, "run queue waits     p50 < %v, p99 < %v\n", r.WaitQuantile(0.5), r.WaitQuantile(0.99))
	if c := r.Throttling; c != nil {
		fmt.Fprintf(w, "cpu.stat            throttled in %d of %d periods, %.3fs\n", c.Throttled, c.Periods, c.Time.Seconds())
	}
	if r.Dropped > 0 {
		fmt.Fprintf(w, "WARNING: %d threads did not fit in the map; totals are too low\n", r.Dropped)
	}
	fmt.Fprintf(w, "\nblocked, by system call\n")
	for _, b := range r.Blocked[:min(len(r.Blocked), 8)] {
		kind := ""
		if b.Uninterruptible {
			kind = " (uninterruptible)"
		}
		fmt.Fprintf(w, "  %9.3fs %8d times  %s%s\n", b.Time.Seconds(), b.Count, b.Syscall, kind)
	}
	fmt.Fprintf(w, "\nbusiest threads\n  %7s %7s %-16s %9s %9s %9s %8s\n", "TID", "PID", "COMM", "on CPU", "waiting", "sleeping", "faults")
	for _, th := range r.Threads[:min(len(r.Threads), 10)] {
		fmt.Fprintf(w, "  %7d %7d %-16s %8.3fs %8.3fs %8.3fs %8d\n", th.TID, th.PID, th.Comm,
			th.OnCPU.Seconds(), th.Waiting.Seconds(), th.Sleeping.Seconds(), th.Faults)
	}
}
