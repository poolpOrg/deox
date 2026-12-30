/* TestLibrarySignals's host (#2375): it installs a SIGQUIT handler of
 * its own, notes every signal's action, calls into testdata/carchive/
 * greet (the first call starts its runtime; greet_sum starts tasks),
 * and says which actions the library changed. Then it raises SIGQUIT
 * and says whether its own handler ran. A library is to install no
 * handler the host did not ask for: by default the lines are
 * "changed: none" and "own quit handler ran=1". */
#define _POSIX_C_SOURCE 200809L
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <time.h>

#include "libgreet.h"

/* greet's extern host_thread, which host.c defines too. */
uint64_t host_thread(void);
uint64_t host_thread(void) {
	return (uint64_t)(uintptr_t)pthread_self();
}

static volatile sig_atomic_t quits;

static void on_quit(int signo) {
	(void)signo;
	quits++;
}

/* The signals there are to look at: the classic ones, and the realtime
 * ones the C library leaves to programs. */
#define NSIG_SEEN 65

int main(void) {
	struct sigaction sa, before[NSIG_SEEN], after;
	memset(&sa, 0, sizeof sa);
	sa.sa_handler = on_quit;
	sigemptyset(&sa.sa_mask);
	sigaction(SIGQUIT, &sa, NULL);
	for (int s = 1; s < NSIG_SEEN; s++) {
		if (sigaction(s, NULL, &before[s]) != 0) memset(&before[s], 0, sizeof before[s]);
	}
	printf("add=%d sum=%lld\n", greet_add(2, 3), (long long)greet_sum(100));
	int changed = 0;
	for (int s = 1; s < NSIG_SEEN; s++) {
		if (sigaction(s, NULL, &after) != 0) continue;
		if (after.sa_handler != before[s].sa_handler || (after.sa_flags & SA_SIGINFO) != (before[s].sa_flags & SA_SIGINFO)) {
			printf("changed: %d (%s)\n", s, s < 32 ? strsignal(s) : "realtime");
			changed++;
		}
	}
	if (changed == 0) printf("changed: none\n");
	raise(SIGQUIT);
	struct timespec ts = {0, 100 * 1000 * 1000};
	nanosleep(&ts, NULL);
	printf("own quit handler ran=%d\n", (int)quits);
	return 0;
}
