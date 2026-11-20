package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A resolver that takes 0.7 s to say that slow.test is this machine,
// and says at once that missing.test does not exist.
const slowResolver = `#define _GNU_SOURCE
#include <dlfcn.h>
#include <netdb.h>
#include <string.h>
#include <unistd.h>
int getaddrinfo(const char *node, const char *service, const struct addrinfo *hints, struct addrinfo **res) {
	int (*real)(const char *, const char *, const struct addrinfo *, struct addrinfo **) = dlsym(RTLD_NEXT, "getaddrinfo");
	if (hints != NULL && (hints->ai_flags & AI_NUMERICHOST) != 0) return real(node, service, hints, res);
	if (node != NULL && strcmp(node, "slow.test") == 0) {
		usleep(700000);
		return real("127.0.0.1", service, hints, res);
	}
	if (node != NULL && strcmp(node, "missing.test") == 0) return EAI_NONAME;
	return real(node, service, hints, res);
}
`

// TestLookupOffTheWorker: a host name is looked up on a thread of its
// own while the task that asked parks, so with one worker the other
// tasks run during a lookup that takes most of a second, a stop channel
// ends the wait at once, and the answer that comes after it is dropped.
func TestLookupOffTheWorker(t *testing.T) {
	if runtime.GOOS != "linux" || isMusl(t) {
		t.Skip("the preloaded resolver is written against glibc")
	}
	bin := buildFile(t, sharedCache(t), "dns.aj", nil)
	dir := t.TempDir()
	shim := filepath.Join(dir, "slow.c")
	if err := os.WriteFile(shim, []byte(slowResolver), 0o644); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "slow.so")
	if out, err := exec.Command("cc", "-shared", "-fPIC", "-o", lib, shim, "-ldl").CombinedOutput(); err != nil {
		t.Skipf("cannot build the preloaded library: %v\n%s", err, out)
	}
	const want = "other tasks ran during the lookup\nstopped during the lookup\nthe next lookup is answered\na name that does not exist: not found\n"
	for _, workers := range []string{"1", "4"} {
		t.Run(workers, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin)
			cmd.Env = append(os.Environ(), "LD_PRELOAD="+lib, "ALJUNA_WORKERS="+workers)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if string(out) != want {
				t.Errorf("got:\n%swant:\n%s", out, want)
			}
		})
	}
}
