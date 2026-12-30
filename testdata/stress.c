// Workloads with a known shape. Each worker thread prints what the kernel
// itself says about it just before finishing:
//
//   thread TID ONCPU_NS WAIT_NS FAULTS
//
// ONCPU and WAIT come from /proc/thread-self/schedstat, FAULTS from getrusage.
#define _GNU_SOURCE
#include <pthread.h>
#include <sched.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/resource.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

static void report(void)
{
	unsigned long long on = 0, wait = 0;
	FILE *f = fopen("/proc/thread-self/schedstat", "r");
	if (!f || fscanf(f, "%llu %llu", &on, &wait) != 2) {
		perror("schedstat");
		exit(1);
	}
	fclose(f);
	struct rusage r;
	getrusage(RUSAGE_THREAD, &r);
	printf("thread %ld %llu %llu %ld\n", syscall(SYS_gettid), on, wait, r.ru_minflt + r.ru_majflt);
	fflush(stdout);
}

static double now(void)
{
	struct timespec t;
	clock_gettime(CLOCK_MONOTONIC, &t);
	return t.tv_sec + t.tv_nsec / 1e9;
}

static void nap(long ms)
{
	struct timespec t = { ms / 1000, (ms % 1000) * 1000000 };
	nanosleep(&t, NULL);
}

static double spin_seconds;

static void *spin(void *arg)
{
	volatile unsigned long x = 0;
	for (double end = now() + spin_seconds; now() < end;)
		for (int i = 0; i < 10000; i++)
			x += i;
	report();
	return NULL;
}

static int fds[2], back[2];
static long rounds, gap_ms;

static void *writer(void *arg)
{
	for (long i = 0; i < rounds; i++) {
		nap(gap_ms);
		if (write(fds[1], "x", 1) != 1)
			exit(1);
	}
	return NULL;
}

static void *echo(void *arg)
{
	char c;
	while (read(fds[0], &c, 1) == 1)
		if (write(back[1], &c, 1) != 1)
			break;
	return NULL;
}

int main(int argc, char **argv)
{
	const char *mode = argc > 1 ? argv[1] : "";
	long a = argc > 2 ? atol(argv[2]) : 0, b = argc > 3 ? atol(argv[3]) : 0;

	if (!strcmp(mode, "spin")) { // spin MILLISECONDS THREADS [CPU]
		if (argc > 4) { // every thread inherits the affinity
			cpu_set_t set;
			CPU_ZERO(&set);
			CPU_SET(atoi(argv[4]), &set);
			if (sched_setaffinity(0, sizeof set, &set)) {
				perror("sched_setaffinity");
				return 1;
			}
		}
		spin_seconds = a / 1000.0;
		pthread_t t[64];
		for (long i = 0; i < b && i < 64; i++)
			pthread_create(&t[i], NULL, spin, NULL);
		for (long i = 0; i < b && i < 64; i++)
			pthread_join(t[i], NULL);
	} else if (!strcmp(mode, "nap")) { // nap COUNT MILLISECONDS
		for (long i = 0; i < a; i++)
			nap(b);
		report();
	} else if (!strcmp(mode, "fault")) { // fault PAGES
		long page = sysconf(_SC_PAGESIZE);
		char *m = mmap(NULL, a * page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
		if (m == MAP_FAILED) {
			perror("mmap");
			return 1;
		}
		madvise(m, a * page, MADV_NOHUGEPAGE); // one fault per page
		for (long i = 0; i < a; i++)
			m[i * page] = 1;
		report();
	} else if (!strcmp(mode, "pipe")) { // pipe COUNT MILLISECONDS: blocked in read
		rounds = a, gap_ms = b;
		if (pipe(fds))
			return 1;
		pthread_t t;
		pthread_create(&t, NULL, writer, NULL);
		char c;
		for (long i = 0; i < a; i++)
			if (read(fds[0], &c, 1) != 1)
				return 1;
		pthread_join(t, NULL);
		report();
	} else if (!strcmp(mode, "pingpong")) { // pingpong ROUNDS: the worst case for overhead
		if (pipe(fds) || pipe(back))
			return 1;
		pthread_t t;
		pthread_create(&t, NULL, echo, NULL);
		char c = 'x';
		double start = now();
		for (long i = 0; i < a; i++)
			if (write(fds[1], &c, 1) != 1 || read(back[0], &c, 1) != 1)
				return 1;
		printf("roundtrips_per_s %.0f\n", a / (now() - start));
	} else {
		fprintf(stderr, "usage: stress spin|nap|fault|pipe|pingpong ...\n");
		return 2;
	}
	return 0;
}
