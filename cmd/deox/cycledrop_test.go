package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// TestCycleDropPhases: the cycle collector runs every member's own drop
// with the whole cycle intact, then releases the members' fields, then
// frees them (SPEC §2.4). A drop that reads another member through a
// handle read freed memory when each member was dropped and freed in
// turn; a drop that kept a handle to a member had its drops run again
// and again. Each program of testdata/cycledrop is built with both
// backends, under AddressSanitizer and as a plain build, whose boxes
// come from the box cache that keeps a size class in the header's
// flags, and its output compared.
// What testdata/cycledrop/taskend.dx, taskstart.dx, taskendsuspend.dx
// and dropwaits.dx print, here and under ThreadSanitizer (tsan_test.go),
// and closure.dx and generic.dx here.
const (
	taskEndOut        = "drop group 1\ndrop group 2\ndrop group 3\ngroup waited\ndrop scope 1\ndrop scope 2\ndrop scope 3\nscope waited\ntask holds capture\ndrop capture 1\ndrop capture 2\ndrop capture 3\ncapture waited\nlive 0\nballast 2\nmain returns\ndrop main 1\ndrop main 2\ndrop main 3\n"
	taskStartOut      = "drop first\ndrop starter\nstarted by a drop\nwaited\n"
	taskEndSuspendOut = "drop fails 1\ndrop fails 2\ndrop fails 3\nfailing waited: boom\nafter failing: live 0\ndrop sends 1\ndrop sends 2\ndrop sends 3\nsends waited\ndrop sleeps 1\ndrop sleeps 2\ndrop sleeps 3\nsleeps waited\nsent 3\nlive 0\nballast 2\n"
	cellEndOut        = "waited: 2000 2000 2000 2000 of 2000 each; live boxes 0\n"
	cellNestedOut     = "outer release returned: 1000 of 1000, inner 500 of 500\nwaited: 1000 of 1000, 500 of 500, 1000 of 1000; live boxes 0\n"
	cellThreadsOut    = "tasks with a short release: 0 of 16\ntotal 80000 of 80000; live boxes 0\nend\n"
	closureOut        = "drop field\nfield: 0 left\ndrop two-boxes holder\ndrop two-boxes link\ntwo boxes: 0 left\ndrop payload\npayload: 0 left\ndrop list\ndrop map\ncontainers: 0 left\ndrop nested\nnested: 0 left\ndrop generic\ngeneric: 0 left\ndrop named type\nnamed type: 0 left\ndrop named tuple\nnamed tuple: 0 left\ndrop named array\nnamed array: 0 left\ndrop not-a-cycle\nafter not-a-cycle\nnot a cycle: 0 left\n"
	genericOut        = "drop handle arg\ndrop handle arg node\nhandle arg: 0 left\ndrop iface arg\niface arg: 0 left\ndrop fn arg\nfn arg: 0 left\ndrop fn result\nfn result: 0 left\ndrop fn param\nfn param: 0 left\ndrop nested inner\ndrop nested node\ndrop nested outer\nnested: 0 left\ndrop generic function\ngeneric function: 0 left\ndrop negative int\ndrop negative string\nafter negative\nnegative: 0 left\n"
	dropWaitsOut      = "drop waiter: starts a task and waits\ndrop inner 1\ndrop inner 2\ndrop inner 3\ndrop waiter: waited\nlive 0\ndrop waiter: starts a task and waits\ndrop inner 1\ndrop inner 2\ndrop inner 3\ndrop waiter: waited\ntask with a waiting drop waited\nlive 0\nballast 2\n"
)

func TestCycleDropPhases(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		file    string
		out     string
		panic   string // the panic's message, when the program ends in one
		posix   bool   // calls pthread_create
		workers string // DEOX_WORKERS, when the program asks for more than one
		// unordered compares each run of consecutive "drop " lines as a
		// set: SPEC §2.4 says each member's drop runs once, the cycle
		// whole, and fixes no order among a cycle's members (#1995's
		// rows; the leader's rule: a count and a set, not an order no
		// rule states).
		unordered bool
	}{
		// Each drop reads the other member's name.
		{file: "neighbours.dx", out: "drop b -> a\ndrop a -> b\nlive 0\n"},
		// A ring of a hundred, each drop reading its successor.
		{file: "ring.dx", out: "drop n75 -> n76\ndrop n0 -> n1\ndrop n25 -> n26\ndrop n50 -> n51\nlive 0\n"},
		// Each drop keeps a handle to the other member in a sink main
		// holds: both are kept, each drop has run once, and both read.
		{file: "resurrect.dx", out: "drop b\ndrop a\nkept 2\nkept id a\nkept id b\n"},
		// A drop that panics in a collection ends the program, once the
		// panic's cleanup has dropped the other member (#2121).
		{file: "panic.dx", out: "drop b\ndrop a\n", panic: "panic: drop b"},
		// A chain that is no cycle: the head's drop reads the leaf before
		// the leaf is dropped, as it always did.
		{file: "chain.dx", out: "end\ndrop head h, leaf l\ndrop leaf l\n"},
		// A cycle a live object holds is not collected until it lets go.
		{file: "held.dx", out: "collected while held\ndrop a -> b\ndrop b -> a\nlive 0\n"},
		// One pair of a type with a drop that reads nothing, collected
		// twice: the smallest program that ended in a segmentation fault
		// (and a use after free in dx_dec under the sanitizer).
		{file: "twice.dx", out: "live 0\n"},
		// A chain thirty thousand long, on a 256 KiB stack, through a
		// field, a closure's environment, an interface value and a
		// generic instance: a collection walks it without recursing one
		// level a node (#2264).
		{file: "deepfield.dx", out: "head 29999\ndropped\n"},
		{file: "deepenv.dx", out: "head 29999\ndropped\n"},
		{file: "deepiface.dx", out: "head 29999\ndropped\n"},
		{file: "deepgeneric.dx", out: "head 29999\ndropped\n"},
		// A ring thirty thousand long, garbage: collect_white walks it
		// whole, and each member's drop runs (gpu's review of #2270).
		{file: "deepring.dx", out: "drop 0\nlive 0\n"},
		// Cycles closed by a moved last handle, past the threshold: an
		// offer that collected freed the cycle while the statement still
		// used it, a push's hold or the store's place (#1992).
		{file: "offered.dx", out: "live 0\n"},
		// A cycle closed while a call holds its object (upsert's
		// function runs after its store), collected in the middle of
		// it: the held box is kept and buffered again, and taken after
		// the call. A use after free before.
		{file: "heldupsert.dx", out: "after upsert\ndrop t\nlive 0\n"},
		// The held box one member of a larger garbage cycle: the other
		// member is kept with it, and both go after the call.
		{file: "heldmember.dx", out: "after upsert\ndrop t\ndrop u\nlive 0\n"},
		// asm's shape: insert into a key already there, its in-call
		// poll at the threshold (the held box kept).
		{file: "heldinsert.dx", out: "drop other\nafter insert\ndrop existing\nlive 0\n"},
		// Two tasks at once, each with held cycles past its threshold:
		// the white and held lists are each task's own (values'
		// review, #2017); main failed every run of twelve.
		{file: "heldtasks.dx", out: "live 0\n"},
		// Four tasks collecting at once (#2017): main failed every run.
		{file: "taskcollect.dx", out: "live 0\n"},
		// Cycles through an interface value, four tasks collecting at
		// once (#2010): the interface boxes are candidates of the task
		// that made them.
		{file: "ifacetasks.dx", out: "tasks: 0 left\nballast 8\n"},
		// A module whose holder and interface are in one package and the
		// type that closes the cycle in main, each package a unit of its
		// own (#2010, values' review): every unit reads the whole
		// program's interface map, so the table's slots agree.
		{file: "ifaceunits", out: "drop holder across\nacross units: 0 left\ndrop holder dropped there\ndropped in the other unit: 0 left\ndrop holder generic there\nconverted in the other unit: 0 left\ndrop holder forwarded there\nforwarded in the other unit: 0 left\ndrop holder wrapped there\nwrapped in the other unit: 0 left\n"},
		// Cycles through a closure's captures (#1995): the holder, a
		// second box, an enum payload, a list and a map, a captured
		// function value, a generic capture and a named function type,
		// each collected; a named tuple and a named array type holding a
		// handle, which leaked before #1995 for the same reason as the
		// named function type (values' probes); and a
		// closure that captures no handle, whose holder is no candidate
		// and goes with its last handle.
		{file: "closure.dx", out: closureOut, unordered: true},
		// A named handle type holding its cycle, collected since the
		// named type is walked over every kind it can be; on the LLVM
		// backend too since it lays one out (#2147).
		{file: "namedhandle.dx", out: "drop named handle\nnamed handle: 0 left\n"},
		// A named type over a generic type's instance holding its
		// cycle: a List and a program's own generic struct, each bound
		// to a handle (SPEC §2.4's `type Kids = List[shared Node]`,
		// #2184), and a named Option of a handle, which the LLVM
		// backend's program crashed on before #2185.
		{file: "namedgeneric.dx", out: "drop named list\nnamed list: 0 left\ndrop named generic struct\nnamed generic struct: 0 left\ndrop named option\nnamed option: 0 left\n"},
		// A closure that may cross tasks (#2222), called by two tasks
		// at once and then held in a cycle: collected through its
		// dx_fn_desc_shared, what it holds freed once.
		{file: "sharedclosure.dx", out: "crossed 21600\ndrop shared closure\nshared closure: 0 left\n"},
		// Cycles through a generic holder whose type parameter is bound
		// to a handle, an interface, a function type, named in a fn
		// field's result or parameter, nested, or bound in a generic
		// function (#2142); and G[int], G[string], no candidates.
		{file: "generic.dx", out: genericOut, unordered: true},
		// Four tasks collecting closure cycles at once.
		{file: "closuretasks.dx", out: "live 0\n"},
		// A drop that panics in a closure cycle's collection.
		{file: "closurepanic.dx", out: "drop a\ndrop b\n", panic: "panic: drop b", unordered: true},
		// A collection's lists are the collecting thread's, used up to
		// its members' drops (#2017, kept within a task's size): a
		// drop that collects again on the same thread, and drops that
		// sleep while other tasks collect.
		{file: "dropcollect.dx", out: "drop loud 0\ndrop loud 1\ndrop loud 2\nlive 0\n"},
		{file: "dropsuspend.dx", out: "live 0\n"},
		// A match binding into a box's list across the arm's move of the
		// box's last handle into the box, and the same with the box
		// buffered earlier and churn starting the collection inside the
		// arm: the subject is a copy, so the binding owns its own; the
		// LLVM backend bound the list's element itself and read it freed
		// (#2013, #2014). And the lent let beside them, a copy as well.
		{file: "matchmove.dx", out: "drop pattern\nread: pattern second, a heap string long enough\nlive 0\n"},
		{file: "matchbuffered.dx", out: "drop pattern\npattern read: pattern second, a heap string long enough\nb: 0\n"},
		{file: "lentmove.dx", out: "drop lent\nread: lent first, a heap string long enough\nlive 0\n"},
		// A task's end collects until no cycle is left, and its group
		// or scope counts it out only after (#2045): chains of drops
		// three deep, each drop before its wait returns; a drop at a
		// task's end that starts a task in the same group, which the
		// wait main is in waits for; and destructors that close a new
		// cycle every time, which trap past DX_END_COLLECTIONS with no
		// further drop run.
		{file: "taskend.dx", out: taskEndOut},
		{file: "taskstart.dx", out: taskStartOut},
		{file: "endtrap.dx", out: "drop 998\ndrop 999\ndrop 1000\n", panic: "panic: a task's end: its destructors kept closing cycles after 1000 collections"},
		// The trap's negative: a new cycle for exactly 1000 collections,
		// then none, ends without it.
		{file: "endnotrap.dx", out: "drop 999\ndrop 1000\nwaited\n"},
		// asm's shapes: a failing scope task, and end drops that send
		// and that sleep.
		{file: "taskendsuspend.dx", out: taskEndSuspendOut},
		// A drop that waits for a task's end, in main and at a task's
		// end; and a guest task's exit, a deox function a C thread
		// calls.
		{file: "dropwaits.dx", out: dropWaitsOut},
		// A recursive value's cells are freed from the running task's
		// list (#2078): a release that follows a parked one ends its own
		// chain, and a release resumed on another thread drains its own.
		{file: "cellpark.dx", out: "B's release returned: B 3000 of 3000 dropped\nafter A resumed: A 3000, B 3000; live boxes 0\nend\n"},
		{file: "cellthreads.dx", out: cellThreadsOut},
		// A task that ends right after a parked release; a scope
		// cancelled while its task releases; a release nested in the
		// same task's, both parking: each chain whole when its outermost
		// release returns (#2078).
		{file: "cellend.dx", out: cellEndOut},
		{file: "cellcancel.dx", out: "scope waited: boom\ndropped 2000 of 2000; live boxes 0\n"},
		{file: "cellnested.dx", out: cellNestedOut},
		// A drop that panics mid-release while another task's release
		// is parked, four workers: the panic ends the program, and its
		// unwinding drops nothing of the chain again (#2078, #2080).
		{file: "cellpanic.dx", out: "dropped before the panic: 599\n", panic: "panic: an item's drop panics", workers: "4"},
		// A drop that panics mid-release leaves the release's list: the
		// unwind drops the cells it had queued, then lets it go, so that
		// the cleanups after release their values as any release does
		// (#2101). What the panic did not reach stays, counted.
		{file: "cellunwind.dx", out: "keep 100 of 100; the panicking chain 24 of 50; live boxes 52\n", panic: "panic: an item's drop panics"},
		{file: "cellqueued.dx", out: "keep 100 of 100; the panicking chain 48 of 50; live boxes 3\n", panic: "panic: an item's drop panics"},
		// A member's drop that panics: the panic's cleanup drops the
		// collection's other members (#2121), and the report's
		// collection in it drops a second cycle (#2112). Before #2112
		// the second collection returned at once (live 4); before #2121
		// a was left (live 2).
		{file: "collectagain.dx", out: "drop b\ndrop a\ndrop d\ndrop c\nlive 0\n", panic: "panic: drop b"},
		// Two members' drops that panic in one collection: each drop
		// runs once, each field is dropped once (#2121).
		// A member's drop in the drain keeps another member: both are
		// alive again, neither drop runs twice, and the report reads
		// them (#2121).
		{file: "collectkeep.dx", out: "drop b\ndrop a\nkept 1\nkept id b, next a\n", panic: "panic: drop b"},
		{file: "collecttwice.dx", out: "drop b\ndrop a\ntag of 1b, on the heap long enough\ntag of 1a, on the heap long enough\ndrop d\ndrop c\ntag d\ntag c\nlive 0\n", panic: "panic: drop a"},
		{file: "guestend.dx", out: "drop guest 1\ndrop guest 2\ndrop guest 3\njoined\n", posix: true},
	}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, backend := range backends {
		for _, mode := range []string{"asan", "plain"} {
			for _, tc := range cases {
				t.Run(backend+"/"+mode+"/"+tc.file, func(t *testing.T) {
					if tc.posix && runtime.GOOS == "windows" {
						t.Skip("pthread_create is POSIX's")
					}
					src, err := filepath.Abs(filepath.Join("testdata", "cycledrop", tc.file))
					if err != nil {
						t.Fatal(err)
					}
					bin := filepath.Join(t.TempDir(), "prog")
					build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
					build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
					if mode == "asan" {
						build.Env = append(build.Env, "DEOX_CFLAGS=-fsanitize=address -g")
					}
					if out, err := build.CombinedOutput(); err != nil {
						if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
							t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
						}
						t.Fatalf("build: %v\n%s", err, out)
					}
					cmd := exec.Command(bin)
					if tc.workers != "" {
						cmd.Env = append(os.Environ(), "DEOX_WORKERS="+tc.workers)
					}
					var stdout, stderr strings.Builder
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					err = cmd.Run()
					if strings.Contains(stderr.String(), "AddressSanitizer") {
						t.Fatalf("a drop read what the collector had freed:\n%s", stderr.String())
					}
					if tc.panic != "" {
						if err == nil || !strings.Contains(stderr.String(), tc.panic) {
							t.Errorf("want the panic %q, got exit %v:\n%s", tc.panic, err, stderr.String())
						}
					} else if err != nil {
						t.Errorf("exit %v:\n%s", err, stderr.String())
					}
					got, want := stdout.String(), tc.out
					if tc.unordered {
						got, want = sortDropRuns(got), sortDropRuns(want)
					}
					if got != want {
						t.Errorf("output:\n%s\nwant:\n%s", stdout.String(), tc.out)
					}
				})
			}
		}
	}
}

// sortDropRuns sorts each run of consecutive lines that start with
// "drop ": the drops of one collected cycle, whose order no rule fixes.
func sortDropRuns(s string) string {
	lines := strings.SplitAfter(s, "\n")
	for i := 0; i < len(lines); {
		j := i
		for j < len(lines) && strings.HasPrefix(lines[j], "drop ") {
			j++
		}
		if j > i {
			sort.Strings(lines[i:j])
			i = j
		} else {
			i++
		}
	}
	return strings.Join(lines, "")
}

// TestNodeLayersShareCache builds, with one cache, a program without
// node layers and then one with them (#2042): a unit's object is cached
// under its whole C text, which the program's interface map shapes (a
// layer's layout, the walks' offset term, a table's slots and ids), so
// the second build links none of the first's objects that disagree with
// it. The second runs under AddressSanitizer with its own output.
func TestNodeLayersShareCache(t *testing.T) {
	if testing.Short() {
		t.Skip("builds two programs under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	build := func(src string) string {
		bin := filepath.Join(t.TempDir(), "prog")
		cmd := exec.Command(driver(t), "build", "-o", bin, src)
		cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache, "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address -g")
		if out, err := cmd.CombinedOutput(); err != nil {
			if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
				t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
			}
			t.Fatalf("build %s: %v\n%s", src, err, out)
		}
		return bin
	}
	plain, err := filepath.Abs(filepath.Join("testdata", "cycledrop", "ifacetasks.dx"))
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := filepath.Abs(filepath.Join("testdata", "cycledrop", "ifaceunits"))
	if err != nil {
		t.Fatal(err)
	}
	build(plain)
	bin := build(nodes)
	cmd := exec.Command(bin)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || strings.Contains(stderr.String(), "AddressSanitizer") {
		t.Fatalf("exit %v:\n%s", err, stderr.String())
	}
	if want := "forwarded in the other unit: 0 left\n"; !strings.Contains(stdout.String(), want) {
		t.Errorf("output:\n%s\nwant a line %q", stdout.String(), want)
	}
}

// TestPanicKeepsHolds runs testdata/cycledrop/holds.dx once per shape,
// on both backends, plain and under AddressSanitizer: a panic inside an
// operation that holds a handle's object, exclusively or by a counted
// borrow, does not give the hold back (SPEC §11.14, #2118), so the
// collection the report runs in the panic's cleanup keeps the cycle the
// object is in, "live 2", h and p not dropped. A shape that holds
// nothing across the panic gives "live 0". Giving the holds back cost a
// cleanup entry on every such operation (#2124's measurements).
func TestPanicKeepsHolds(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs(filepath.Join("testdata", "cycledrop", "holds.dx"))
	if err != nil {
		t.Fatal(err)
	}
	shapes := []string{"control", "method", "field", "upsert", "sort", "temp", "forloop", "operand", "mutarg", "iface", "ifaceread"}
	// What holds nothing across the panic.
	free := map[string]bool{"control": true, "temp": true, "mutarg": true}
	backends := []string{"c"}
	if _, err := llvmClang(); err == nil {
		backends = append(backends, "llvm")
	}
	for _, backend := range backends {
		for _, mode := range []string{"asan", "plain"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				bin := filepath.Join(t.TempDir(), "holds")
				build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
				build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std)
				if mode == "asan" {
					build.Env = append(build.Env, "DEOX_CFLAGS=-fsanitize=address -g")
				}
				if out, err := build.CombinedOutput(); err != nil {
					if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
						t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
					}
					t.Fatalf("build: %v\n%s", err, out)
				}
				for _, shape := range shapes {
					cmd := exec.Command(bin, shape)
					var stdout, stderr strings.Builder
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					err := cmd.Run()
					got := stdout.String()
					if err == nil || !strings.Contains(stderr.String(), "panic: boom") || strings.Contains(stderr.String(), "AddressSanitizer") {
						t.Errorf("%s: want the panic and no sanitizer report, got exit %v:\n%s", shape, err, stderr.String())
					}
					switch {
					case free[shape] && (!strings.Contains(got, "drop h\n") || !strings.Contains(got, "drop p\n") || !strings.HasSuffix(got, "report: live 0\n")):
						t.Errorf("%s: holding nothing across the panic, the cycle should be collected:\n%s", shape, got)
					case !free[shape] && (strings.Contains(got, "drop h\n") || strings.Contains(got, "drop p\n") || !strings.HasSuffix(got, "report: live 2\n")):
						t.Errorf("%s: the hold the panic left should keep the cycle (SPEC §11.14); it is given back now:\n%s", shape, got)
					}
				}
			})
		}
	}
}
