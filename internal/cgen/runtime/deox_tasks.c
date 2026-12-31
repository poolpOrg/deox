/* Tasks for a WebAssembly build (-target wasi/wasm32), on one thread
 * (docs/freestanding.md). deox_wasi.c includes this. A task is a
 * shadow stack of its own in linear memory and a buffer of its own for
 * Asyncify, binaryen's pass that lets a function return to its caller
 * with its frame saved and be called again to go on: parking a task
 * unwinds its frames back to the scheduler (dx_wasm_schedule, which is
 * not instrumented), and running it again rewinds them. The park is the
 * import dx.park, a module of four instructions (deox_park.wat) that
 * the build merges in after Asyncify: called, it starts the unwind;
 * called again by the rewind, it stops it.
 *
 * WebAssembly's stack pointer is the global __stack_pointer, which the
 * unwind leaves as it was in the task: the scheduler sets it to each
 * task's own. What else belongs to a task, the chain of cleanups a
 * panic runs and the stack's limit, is switched with it.
 *
 * Channels, select and wait groups are the hosted runtime's own code
 * (deox.c), copied: a lock is nothing on one thread, and parking and
 * readying a task are this scheduler's. */

typedef int dx_lock_t;

/* The freestanding runtime's chain of cleanups (deox_free.c), which is
 * the running task's. */
extern dx_pad *dx_pads;
#define dx_lock_nop(m) ((void)(m))

#ifdef DX_WASM_JSPI
/* Built with -jspi (deox web): no Asyncify. A task is a call of
 * dx_jspi_run that the page makes through WebAssembly.promising, and
 * the park is the page's function dx.park, through
 * WebAssembly.Suspending: called, it gives the page a promise and the
 * engine keeps the task's frames, on a stack of the engine's own, until
 * the page settles it. The page drives the scheduler (dx_jspi_pick),
 * as it drives dx_web_resume in a build with Asyncify. */
__attribute__((import_module("dx"), import_name("park"))) void dx_jspi_park_import(int32_t task);
/* The module's own stack pointer, which the page's calls between two
 * tasks' runs (dx_jspi_pick, dx_web_settle, a callback, the exit) use:
 * set by dx_web_start, given back before each park and at each task's
 * end. Without it they ran on the parked task's stack, or on one that
 * had ended and been freed. */
static uintptr_t dx_jspi_sp;
#else
__attribute__((import_module("dx"), import_name("park"))) void dx_wasm_park_import(void *data);
__attribute__((import_module("asyncify"), import_name("stop_unwind"))) void dx_asyncify_stop_unwind(void);
__attribute__((import_module("asyncify"), import_name("start_rewind"))) void dx_asyncify_start_rewind(void *data);
#endif

#ifndef DX_WASM_SP_DECLARED /* deox_core.h declares it where DX_SP() reads it */
__asm__(".globaltype __stack_pointer, i32");
#endif
static inline uintptr_t dx_wasm_get_sp(void) {
	uintptr_t sp;
	__asm__ volatile("global.get __stack_pointer\n\tlocal.set %0" : "=r"(sp));
	return sp;
}
static inline void dx_wasm_set_sp(uintptr_t sp) { __asm__ volatile("local.get %0\n\tglobal.set __stack_pointer" ::"r"(sp)); }

#define DX_WASM_STACK (256 * 1024)  /* a task's stack, as the hosted default */
#ifdef DX_WASM_JSPI
#define DX_WASM_FRAMES 0            /* the engine keeps a parked task's frames */
#else
#define DX_WASM_FRAMES (64 * 1024)  /* what Asyncify saves of a parked task's frames */
#endif

enum { DX_WAIT_NONE, DX_WAIT_CHAN_SEND, DX_WAIT_CHAN_RECV, DX_WAIT_SELECT, DX_WAIT_FOREVER, DX_WAIT_SLEEP, DX_WAIT_FD, DX_WAIT_WG, DX_WAIT_MUTEX };

typedef struct { void *start, *end; } dx_wasm_frames;

struct dx_task {
	void (*fn)(void *);
	void *arg;
	/* Its drops in progress and those deferred (deox_core.h, #1377),
	 * made the running ones while it runs: a drop may park. */
	dx_drops drops;
	/* The list of its release of a recursive value's cells, on that
	 * release's stack, NULL otherwise; the running slot while it runs
	 * (dx_cells_slot): a release may park in a drop (#2078). */
	dx_cells *cells;
	/* The head of its list of mutexes held through lock and get, the
	 * running one while it runs (dx_held_slot): f may park (#2105). */
	dx_mutex *held;
	/* Its cycle roots, the running ones while it runs (dx_roots_cur):
	 * the collector is per task, as in a hosted build (SPEC §2.4,
	 * #2047), and a task's end collects its own. */
	dx_roots roots;
	char *stack;            /* DX_WASM_STACK bytes */
	dx_wasm_frames *frames; /* and DX_WASM_FRAMES after it */
	uintptr_t sp;           /* where its stack pointer was when it parked */
	dx_pad *pads;           /* its cleanups, while it is not running */
	uintptr_t scrub;        /* its scrub mark, while it is not running (deox.c, struct dx_task) */
	bool started, done;
	/* Its captures are being destroyed (dx_task_closure_run): outside
	 * the scope's cancellation, but a group dropped there still knows
	 * its own task and never joins itself (deox.c, #1855, #1851). */
	bool cleaning_captures;
	int64_t wake;           /* a sleeper's deadline */
	dx_task *next;          /* in the run queue */
	/* Among the sleepers, a link of its own: a sleep that also waits on
	 * a stop channel (dx_sleep_on) is readied by the channel while it is
	 * still among them, and leaves them when it runs (#2130). */
	dx_task *sleep_next;
	/* That sleep's claim, shared with its waiters on the stop channels:
	 * its deadline wakes it only by claiming it first, or NULL. */
	struct dx_sel *sleep_sel;
	dx_scope *scope;        /* the task scope's node, or NULL (deox.h) */
	dx_chan *stop;          /* and its stop channel */
};

static dx_task *dx_wasm_cur, *dx_wasm_main;

/* The running task between two runs (#2079): none. The page calls in
 * then, a js.Func from a microtask or an event, an export, and such a
 * call runs in no task: the last task run, or the one just picked, is
 * not its own. A scope or a group it opens is no child of that task's,
 * task.cancelled() is that task's no more, and a group whose last
 * handle it drops is not taken for its own. A task, not NULL, with no
 * scope and no stop, so that what reads the running task finds the
 * program's, and a call that would wait, a sleep, a lock or a
 * channel's, is refused where it parks (dx_wasm_park) as before. Before
 * the first run it stays NULL, on purpose: that is "not in a task",
 * package initialization, which the simulator's yield points
 * (dx_sim_yield_point) skip; none from the start would park init as a
 * task. */
static dx_task dx_wasm_none;

#ifdef DX_WASM_JSPI
/* What a task's run makes its own, and the program's between two runs
 * (#2062, #2047, #2068, #2078, #2079): the running task itself
 * (dx_wasm_cur, dx_wasm_none between runs), the cleanups a panic would
 * run (dx_pads), the stack scrub's mark, the bound of the stack, the
 * cycle roots, the running drop list and the cells waiting to be
 * freed. The page calls in between two runs, a js.Func from a
 * microtask, an export, dx_jspi_wait's deadlock, on the module's own
 * stack: with the parked task's, a panic there ran that task's
 * cleanups, a closure there took that task's mark for an entry above
 * it and skipped its scrub, code there was checked against that
 * task's stack, a cycle it left was buffered into that task's roots,
 * a deep release there, the parked task inside a drop, was put on
 * that task's list, or a recursive value's cell on its cell list, and
 * ran later on its stack, after the release had returned, and a group
 * opened there was a child of that task's scope. They are
 * the task's from where it resumes, or starts, to where it parks or
 * ends, not from dx_jspi_pick on: the page may call in from a
 * microtask queued before the resume. The Asyncify scheduler switches
 * the same around each run. */
static void dx_jspi_give_back(void) {
	dx_wasm_cur = &dx_wasm_none;
	dx_pads = NULL;
	dx_scrub_low = 0;
	dx_stack_limit = (uintptr_t)&__stack_low;
	dx_roots_cur = dx_host_roots();
	dx_drops_cur = dx_host_drops();
	dx_cells_slot = dx_host_cells();
	dx_held_slot = dx_host_held();
}

static void dx_jspi_take(dx_task *t) {
	dx_wasm_cur = t;
	dx_pads = t->pads;
	dx_scrub_low = t->scrub;
	dx_stack_limit = (uintptr_t)t->stack;
	dx_roots_cur = &t->roots;
	dx_drops_cur = &t->drops;
	dx_cells_slot = &t->cells;
	dx_held_slot = &t->held;
}
#endif

/* A task's end collection (#2047): most tasks end with no root, one
 * load. A direct call: Asyncify instruments an indirect one, the end
 * rounds' pointer, more heavily (pingpong's 100,000 tasks: +1.7%
 * instructions against +0.6%). */
static inline void dx_wasm_end_collect(void) {
	if (dx_roots_cur->nroots > 0) dx_collect_end();
}
static dx_task *dx_wasm_runq, *dx_wasm_runq_tail, *dx_wasm_sleepers;
static volatile int dx_wasm_unwinding, dx_wasm_rewinding;
static uint32_t dx_rand_state = 2463534242u;

static uint32_t dx_rand(void) {
#ifdef DX_SIM
	(void)dx_rand_state;
	return (uint32_t)(dx_wasi_splitmix(&dx_wsim.choice) >> 32);
#endif
	uint32_t x = dx_rand_state;
	x ^= x << 13;
	x ^= x >> 17;
	x ^= x << 5;
	return dx_rand_state = x;
}

static dx_task *dx_current(void) { return dx_wasm_cur; }

static void dx_ready(dx_task *t) {
	t->next = NULL;
	if (dx_wasm_runq_tail) dx_wasm_runq_tail->next = t;
	else dx_wasm_runq = t;
	dx_wasm_runq_tail = t;
}

/* What a task cannot start without: its stack and Asyncify's buffer,
 * 320 KiB of a module's memory, which wasm32 holds 4 GiB of at most:
 * some thirteen thousand tasks at once. */
#define DX_WASM_NO_TASK "out of memory for a task's stack: a task of a wasm32 module takes 320 KiB of its memory, which holds 4 GiB at most"

/* A task, or NULL when there is no memory for it, with nothing taken. */
static dx_task *dx_task_try_new(void (*fn)(void *), void *arg) {
	dx_task *t = calloc(1, sizeof *t);
	char *mem = malloc(DX_WASM_STACK + sizeof(dx_wasm_frames) + DX_WASM_FRAMES);
	if (t == NULL || mem == NULL) {
		free(t);
		free(mem);
		return NULL;
	}
	t->fn = fn;
	t->arg = arg;
	t->roots.threshold = 64;
	t->stack = mem;
	t->frames = (dx_wasm_frames *)(mem + DX_WASM_STACK);
	t->frames->start = (char *)t->frames + sizeof(dx_wasm_frames);
	t->frames->end = (char *)t->frames->start + DX_WASM_FRAMES;
	return t;
}

static dx_task *dx_task_new(void (*fn)(void *), void *arg) {
	dx_task *t = dx_task_try_new(fn, arg);
	if (t == NULL) dx_panic_cstr(DX_WASM_NO_TASK);
	return t;
}

/* JavaScript called in, through an export or a js.Func, and its frames
 * are below: no unwind can save them, and nothing parks (docs/js.md).
 * Refused by dx_wasm_park, and by what parks before it queues anything
 * for its wake: dx_web_park, whose waiter, left on dx_web_waits and
 * counted on the page, a later settle would find (#2113). */
static void dx_wasm_refuse_js_park(void) {
	if (dx_js_depth > 0) dx_panic_cstr("a function JavaScript called would park, which it cannot: JavaScript is below it on the stack; start a task, with js.promise, for what waits");
}

/* Gives up the thread until something readies the task: the frames go
 * into the task's buffer and the scheduler runs another. Under
 * Asyncify, the code before the import does not run again on the
 * rewind: what is after it does. */
static __attribute__((noinline)) void dx_wasm_park(void) {
	dx_wasm_refuse_js_park();
	dx_task *t = dx_wasm_cur;
	t->sp = dx_wasm_get_sp();
#ifdef DX_WASM_JSPI
	t->pads = dx_pads;
	t->scrub = dx_scrub_low;
	dx_jspi_give_back();
	dx_wasm_set_sp(dx_jspi_sp);
	dx_jspi_park_import((int32_t)(uintptr_t)t);
	/* Resumed, the page having picked it (dx_jspi_pick): its stack
	 * pointer, then, by dx_jspi_take, the running task, its cleanups,
	 * mark, bound, roots, drops and cells are its own once more. */
	dx_wasm_set_sp(t->sp);
	dx_jspi_take(t);
#else
	dx_wasm_unwinding = 1;
	dx_wasm_park_import(t->frames);
	dx_wasm_rewinding = 0;
#endif
}

static void dx_park(int why, void *on, dx_lock_t **mus, int n) {
	(void)why;
	(void)on;
	(void)mus;
	(void)n;
	dx_wasm_park();
}

#ifdef DX_SIM
/* A yield point (deox_wasi.c, dx_wsim): at the run's rate another task
 * may run here; not where JavaScript is below, which no unwind saves. */
void dx_sim_yield_point(void) {
	if (dx_wsim.yield <= 0 || dx_wasm_cur == NULL || dx_js_depth > 0) return;
	if ((double)(dx_wasi_splitmix(&dx_wsim.yields) >> 11) * 0x1p-53 < dx_wsim.yield) dx_yield();
}
#endif

void dx_spawn(void (*fn)(void *), void *ctx) {
	dx_ready(dx_task_new(fn, ctx));
#ifdef DX_SIM
	dx_sim_yield_point();
#endif
}

/* A task scope's node (deox.h). The links of the tree are under one
 * lock: scopes are made and ended far less often than they are waited
 * on, and a cancel walks a subtree under it, closing each stop. A child
 * holds a count on its parent while it is linked. */
struct dx_scope {
	dx_hdr hdr;
	int reason;          /* under dx_scope_mu */
	int64_t deadline_ns; /* under dx_scope_mu */
	dx_chan *stop;
	struct dx_scope *parent, *kids, *next, *prev;
	bool ended;
};

static int dx_scope_mu;

static bool dx_scope_cancel_locked(dx_scope *s, int reason) {
	if (s->reason != 0 || s->ended) return false;
	s->reason = reason;
	dx_chan_close(s->stop);
	for (dx_scope *k = s->kids; k != NULL; k = k->next) dx_scope_cancel_locked(k, reason);
	return true;
}

dx_scope *dx_scope_new(dx_size stop_elem) { return dx_scope_child(dx_task_scope(), stop_elem); }

/* Whether the current task runs in s or in a scope below it: a task
 * group's last handle dropped by one of its own tasks must not wait
 * for itself. */
bool dx_scope_holds_current(dx_scope *s) {
	bool in = false;
	/* The task's own scope, also while its captures are destroyed, when
	 * dx_task_scope gives none. */
	dx_scope *current = dx_wasm_cur == NULL ? NULL : dx_wasm_cur->scope;
	for (dx_scope *x = current; x != NULL; x = x->parent)
		if (x == s) {
			in = true;
			break;
		}
	return in;
}

dx_scope *dx_scope_child(dx_scope *p, dx_size stop_elem) {
	dx_scope *s = calloc(1, sizeof *s);
	if (s == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(&s->hdr);
	s->stop = dx_chan_new(stop_elem, 0, NULL);
	if (p == NULL) return s;
	(void)dx_scope_mu;
	s->parent = p;
	dx_inc(&p->hdr);
	s->next = p->kids;
	if (p->kids != NULL) p->kids->prev = s;
	p->kids = s;
	s->deadline_ns = p->deadline_ns;
	if (p->reason != 0) dx_scope_cancel_locked(s, p->reason);
	(void)dx_scope_mu;
	return s;
}

bool dx_scope_cancel(dx_scope *s, int reason) {
	(void)dx_scope_mu;
	bool won = dx_scope_cancel_locked(s, reason);
	(void)dx_scope_mu;
	return won;
}

int dx_scope_reason(dx_scope *s) {
	if (s == NULL) return 0;
	(void)dx_scope_mu;
	int r = s->reason;
	(void)dx_scope_mu;
	return r;
}

int64_t dx_scope_deadline(dx_scope *s) {
	if (s == NULL) return 0;
	(void)dx_scope_mu;
	int64_t d = s->deadline_ns;
	(void)dx_scope_mu;
	return d;
}

void dx_scope_shorten(dx_scope *s, int64_t at_ns) {
	(void)dx_scope_mu;
	if (s->deadline_ns == 0 || at_ns < s->deadline_ns) s->deadline_ns = at_ns;
	(void)dx_scope_mu;
}

/* Takes s out of its parent's children; with close, also closes its
 * stop unless a cancel did. A drop only unlinks: a channel from done()
 * that outlives a context is not closed by its going. */
static void dx_scope_leave(dx_scope *s, bool close) {
	(void)dx_scope_mu;
	dx_scope *p = s->parent;
	if (close && !s->ended && s->reason == 0) dx_chan_close(s->stop);
	if (close) s->ended = true;
	if (p != NULL) {
		if (s->prev != NULL) s->prev->next = s->next;
		else p->kids = s->next;
		if (s->next != NULL) s->next->prev = s->prev;
		s->parent = s->next = s->prev = NULL;
	}
	(void)dx_scope_mu;
	if (p != NULL) dx_scope_drop(p);
}

void dx_scope_end(dx_scope *s) { dx_scope_leave(s, true); }

dx_chan *dx_scope_stop(dx_scope *s) { return s->stop; }

dx_scope *dx_scope_copy(dx_scope *s) {
	dx_inc(&s->hdr);
	return s;
}

void dx_scope_share(dx_scope *s) {
	dx_share(&s->hdr);
	dx_share(&s->stop->hdr);
}

void dx_scope_drop(dx_scope *s) {
	if (!dx_dec(&s->hdr)) return;
	dx_scope_leave(s, false);
	dx_chan_drop(s->stop);
	free(s);
}

typedef struct {
	dx_task_closure f;
	dx_wg *running;
} dx_scoped;

static void dx_task_closure_run(void *p) {
	dx_scoped s = *(dx_scoped *)p;
	free(p);
	s.f.fn(s.f.env);
	dx_task *t = dx_wasm_cur;
	/* What the task left, collected before its captures go (deox.c). */
	dx_wasm_end_collect();
	dx_scope *scope = t->scope;
	/* The captures are destroyed outside cancellation, the task still
	 * in its scope: a group whose last handle they hold must see that
	 * the task is its own and not wait for it (deox.c, #1855, #1851). */
	t->cleaning_captures = true;
	t->stop = NULL;
	if (s.f.drop) s.f.drop(s.f.env);
	/* What the captures' drops left; the task is counted out of its
	 * group or scope only after, so that a wait that returns has seen
	 * every destructor of the task run (#2045, #2047). */
	dx_wasm_end_collect();
	t->scope = NULL;
	t->cleaning_captures = false;
	dx_scope_drop(scope);
	dx_wg_add(s.running, -1);
	if (dx_dec(&s.running->hdr)) dx_wg_free(s.running);
}

/* The caller has counted the task in running already (std/task: add(1),
 * then launch). The task is made before anything else is taken, so that
 * when there is no memory for it the count and the closure can be given
 * back before the panic: a count left for a task that never runs kept
 * the group's drop, in the panic's cleanup, waiting for it, and the
 * panic came out as a deadlock. */
void dx_spawn_scoped(dx_task_closure f, dx_wg *running, dx_scope *scope) {
	dx_scoped *p = malloc(sizeof *p);
	dx_task *t = p == NULL ? NULL : dx_task_try_new(dx_task_closure_run, p);
	if (t == NULL) {
		free(p);
		dx_wg_add(running, -1);
		if (f.drop) f.drop(f.env);
		dx_panic_cstr(DX_WASM_NO_TASK);
	}
	p->f = f;
	p->running = running;
	dx_share(&running->hdr);
	dx_inc(&running->hdr);
	dx_scope_share(scope);
	t->scope = dx_scope_copy(scope);
	t->stop = scope->stop;
	dx_ready(t);
#ifdef DX_SIM
	dx_sim_yield_point();
#endif
}

dx_scope *dx_task_scope(void) {
	return dx_wasm_cur == NULL || dx_wasm_cur->cleaning_captures ? NULL : dx_wasm_cur->scope;
}
dx_chan *dx_task_stop(void) { return dx_wasm_cur == NULL ? NULL : dx_wasm_cur->stop; }


void dx_yield(void) {
	dx_ready(dx_wasm_cur);
	dx_wasm_park();
}

static bool dx_sleep_on(int64_t ns, dx_chan *a, dx_chan *b);

/* A sleeper waits in deadline order; the scheduler wakes it when the
 * clock has passed its deadline and sleeps the thread when nothing else
 * can run. */
static void dx_wasm_sleeper(dx_task *t, int64_t wake) {
	t->wake = wake;
	dx_task **p = &dx_wasm_sleepers;
	while (*p && (*p)->wake <= wake) p = &(*p)->sleep_next;
	t->sleep_next = *p;
	*p = t;
}

static void dx_wasm_sleep(int64_t ns) {
	dx_wasm_sleeper(dx_wasm_cur, dx_now_ns() + ns);
	dx_wasm_park();
}

/* A channel timer (time.after, Timer, Ticker): no task, a unit sent on
 * ch when it fires, and again every period when that is not 0. The
 * timers wait in deadline order, beside the sleepers; one is counted
 * once while it waits and once for its owner. */
typedef struct dx_wasm_ctimer {
	int64_t wake, period;
	dx_chan *ch;
	dx_scope *scope; /* a deadline: cancelled with DeadlineExceeded, no channel */
	int refs;
	bool waiting, stopped;
	struct dx_wasm_ctimer *next;
} dx_wasm_ctimer;

static dx_wasm_ctimer *dx_wasm_ctimers;

static void dx_wasm_ctimer_put(dx_wasm_ctimer *t) {
	dx_wasm_ctimer **p = &dx_wasm_ctimers;
	while (*p && (*p)->wake <= t->wake) p = &(*p)->next;
	t->next = *p;
	*p = t;
	t->waiting = true;
}

static void dx_wasm_ctimer_unref(dx_wasm_ctimer *t) {
	if (--t->refs > 0) return;
	if (t->ch != NULL) dx_chan_drop(t->ch);
	if (t->scope != NULL) dx_scope_drop(t->scope);
	free(t);
}

/* A context's or a scope's deadline: cancels s at the Unix time at_ns,
 * with no task. */
void dx_scope_expire_at(dx_scope *s, int64_t at_ns) {
	dx_wasm_ctimer *t = calloc(1, sizeof *t);
	if (t == NULL) dx_panic_cstr("out of memory");
	t->scope = dx_scope_copy(s);
	t->refs = 1;
	int64_t left = at_ns - dx_unix_ns();
	t->wake = dx_now_ns() + (left > 0 ? left : 0);
	dx_wasm_ctimer_put(t);
}

void *dx_timer_chan_start(int64_t ns, int64_t period, dx_chan *ch, bool owned) {
	dx_wasm_ctimer *t = calloc(1, sizeof *t);
	if (t == NULL) dx_panic_cstr("out of memory");
	t->ch = dx_chan_copy(ch);
	t->period = period;
	t->refs = owned ? 2 : 1;
	t->wake = dx_now_ns() + (ns > 0 ? ns : 0);
	dx_wasm_ctimer_put(t);
	return t;
}

void dx_timer_chan_stop(void *p, bool release) {
	dx_wasm_ctimer *t = p;
	t->stopped = true;
	if (t->waiting) {
		dx_wasm_ctimer **q = &dx_wasm_ctimers;
		while (*q != t) q = &(*q)->next;
		*q = t->next;
		t->waiting = false;
		dx_wasm_ctimer_unref(t);
	}
	if (release) dx_wasm_ctimer_unref(t);
}

/* Fires every channel timer whose time has come. */
static void dx_wasm_fire_ctimers(int64_t now) {
	while (dx_wasm_ctimers && dx_wasm_ctimers->wake <= now) {
		dx_wasm_ctimer *t = dx_wasm_ctimers;
		dx_wasm_ctimers = t->next;
		t->waiting = false;
		if (t->scope != NULL) {
			(void)dx_scope_cancel(t->scope, 2);
			dx_wasm_ctimer_unref(t);
			continue;
		}
		char unit[16] = { 0 };
		(void)dx_chan_try_send(t->ch, unit);
		if (t->period > 0 && !t->stopped) {
			t->wake += t->period;
			if (t->wake <= now) t->wake = now + t->period;
			dx_wasm_ctimer_put(t);
		} else {
			dx_wasm_ctimer_unref(t);
		}
	}
}

/* The first deadline of a sleeper or a channel timer, or 0 for none. */
static int64_t dx_wasm_next_wake(void) {
	int64_t a = dx_wasm_sleepers ? dx_wasm_sleepers->wake : 0;
	int64_t b = dx_wasm_ctimers ? dx_wasm_ctimers->wake : 0;
	if (a == 0) return b;
	if (b == 0 || a < b) return a;
	return b;
}

/* A task in a scope sleeps until its scope's stop, as time.sleep_or. */
void dx_sleep_ns(int64_t ns) {
	if (ns <= 0) {
		dx_yield();
		return;
	}
	if (dx_wasm_cur->stop != NULL) (void)dx_sleep_on(ns, dx_wasm_cur->stop, NULL);
	else dx_wasm_sleep(ns);
}

/* Sleeps for ns or until stop, or the stop of the task's scope, is
 * closed or has a value, which is taken: true when the time passed. */
bool dx_sleep_or(int64_t ns, dx_chan *stop) {
	dx_chan *own = dx_wasm_cur->stop;
	return dx_sleep_on(ns, stop, own == stop ? NULL : own);
}



/* A waiter is a parked task's place in a channel queue. For a select,
 * several waiters share one dx_sel; the first channel to fire claims it
 * with a compare-and-swap, and the others find it taken. */
typedef struct dx_sel {
	int fired; /* 0 open, 1 claimed */
	int index;
} dx_sel;

struct dx_waiter {
	dx_task *task;
	void *elem;
	dx_sel *sel;
	int index;
	bool ok; /* set by the waker: a value arrived (false: closed) */
	dx_waiter *next;
	/* The queue is linked both ways, so that a select withdraws a waiter
	 * without walking to it: a scope's stop channel has a waiter for
	 * every task of the scope that is parked. queued says the waiter is
	 * in a queue. */
	dx_waiter *prev;
	bool queued;
};

static void dx_wq_push(dx_waiter **head, dx_waiter **tail, dx_waiter *w) {
	w->next = NULL;
	w->prev = *tail;
	w->queued = true;
	if (*tail) (*tail)->next = w; else *head = w;
	*tail = w;
}

/* dx_wq_remove takes w out of the queue it is in, if it is in one, in
 * constant time. */
static void dx_wq_remove(dx_waiter **head, dx_waiter **tail, dx_waiter *w) {
	if (!w->queued) return;
	if (w->prev) w->prev->next = w->next; else *head = w->next;
	if (w->next) w->next->prev = w->prev; else *tail = w->prev;
	w->next = w->prev = NULL;
	w->queued = false;
}

/* dx_wq_claim pops the first waiter whose select (if any) has not fired. */
static dx_waiter *dx_wq_claim(dx_waiter **head, dx_waiter **tail) {
	for (dx_waiter *w = *head; w; w = w->next) {
		if (w->sel) {
			int expected = 0;
			if (!__atomic_compare_exchange_n(&w->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE))
				continue;
			w->sel->index = w->index;
		}
		dx_wq_remove(head, tail, w);
		return w;
	}
	return NULL;
}

/* Sleeps for ns, or until a or b (when not NULL) is closed or has a
 * value, which is taken: true when the time passed. One wait on both,
 * as the hosted runtime's (deox.c): a waiter on each channel and the
 * task among the sleepers at its deadline, sharing one claim. Whichever
 * fires first claims it and readies the task, which takes the other
 * down. Before #2130 the channels were looked at between sleeps of at
 * most a millisecond: a sleep was due at its last look, not its
 * deadline, so sleepers the page had stalled past woke in the order
 * they had last looked, and a sleeping task woke every millisecond. */
static bool dx_sleep_on(int64_t ns, dx_chan *a, dx_chan *b) {
	dx_chan *chs[2] = { a, b };
	int nc = b != NULL ? 2 : 1;
	char tmp[2][64];
	void *buf[2] = { NULL, NULL };
	for (int i = 0; i < nc; i++) buf[i] = chs[i]->elem <= sizeof tmp[i] ? (void *)tmp[i] : dx_xmalloc(chs[i]->elem);
	int fired = -1, r = 0;
	for (int i = 0; i < nc && fired < 0; i++)
		if ((r = dx_chan_try_recv(chs[i], buf[i])) != 0) fired = i;
	if (fired >= 0 || ns <= 0 || dx_js_depth > 0) {
		if (r > 0 && chs[fired]->drop_elem) chs[fired]->drop_elem(buf[fired]);
		for (int i = 0; i < nc; i++)
			if (buf[i] != tmp[i]) free(buf[i]);
		/* A call from the page cannot wait: refused before anything is
		 * queued (dx_wasm_refuse_js_park, #2113). */
		if (fired < 0 && ns > 0) dx_wasm_refuse_js_park();
		return fired < 0;
	}
	dx_task *t = dx_wasm_cur;
	dx_sel sel = { 0, -1 };
	dx_waiter cw[2];
	__builtin_memset(cw, 0, sizeof cw);
	for (int i = 0; i < nc; i++) {
		cw[i].task = t;
		cw[i].elem = buf[i];
		cw[i].sel = &sel;
		cw[i].index = i + 1;
		dx_wq_push(&chs[i]->recvq, &chs[i]->recvq_tail, &cw[i]);
	}
	t->sleep_sel = &sel;
	dx_wasm_sleeper(t, dx_now_ns() + ns);
	dx_wasm_park();
	/* Woken by one side: take the other down. A channel that fired
	 * leaves the task among the sleepers, which its deadline would find
	 * claimed; it leaves them now, before its claim leaves this frame. */
	t->sleep_sel = NULL;
	for (dx_task **p = &dx_wasm_sleepers; *p != NULL; p = &(*p)->sleep_next) {
		if (*p == t) {
			*p = t->sleep_next;
			break;
		}
	}
	for (int i = 0; i < nc; i++)
		if (sel.index != i + 1) dx_wq_remove(&chs[i]->recvq, &chs[i]->recvq_tail, &cw[i]);
	bool passed = sel.index == 0;
	if (!passed) {
		int i = sel.index - 1;
		if (cw[i].ok && chs[i]->drop_elem) chs[i]->drop_elem(buf[i]);
	}
	for (int i = 0; i < nc; i++)
		if (buf[i] != tmp[i]) free(buf[i]);
	return passed;
}

/* Readies the sleepers whose deadline is past, in deadline order. A
 * sleep that also waits on a channel is readied by its deadline only if
 * that claims it first: a channel that fired has readied it already. */
static void dx_wasm_wake_sleepers(int64_t now) {
	while (dx_wasm_sleepers && dx_wasm_sleepers->wake <= now) {
		dx_task *s = dx_wasm_sleepers;
		dx_wasm_sleepers = s->sleep_next;
		dx_sel *sel = s->sleep_sel;
		if (sel != NULL) {
			if (sel->fired) continue;
			sel->fired = 1;
			sel->index = 0;
		}
		dx_ready(s);
	}
}

dx_chan *dx_chan_new(dx_size elem_size, dx_size cap, void (*drop_elem)(void *)) {
	dx_chan *c = calloc(1, sizeof *c);
	if (c == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(&c->hdr);
	if (cap > 0) {
		/* A byte at least: a channel of a zero-sized value (a [0]T,
		 * #2492) has cap slots of 0 bytes, and malloc(0) may return
		 * NULL. */
		c->buf = malloc(elem_size * cap > 0 ? elem_size * cap : 1);
		if (c->buf == NULL) dx_panic_cstr("out of memory");
	}
	c->elem = elem_size;
	c->cap = cap;
	c->drop_elem = drop_elem;
	dx_lock_nop(&c->mu);
	return c;
}

static void dx_chan_put(dx_chan *c, const void *elem) {
	dx_size tail = (c->head + c->len) % c->cap;
	memcpy(c->buf + tail * c->elem, elem, c->elem);
	c->len++;
}

/* Marks c as carrying secrets: each slot is wiped once its value is
 * taken, and the buffer when the channel is freed (docs/secrets.md). */
dx_chan *dx_chan_wiping(dx_chan *c) {
	c->wipe = true;
	return c;
}

static void dx_chan_take(dx_chan *c, void *out) {
	memcpy(out, c->buf + c->head * c->elem, c->elem);
	if (c->wipe) dx_rt_wipe(c->buf + c->head * c->elem, c->elem);
	c->head = (c->head + 1) % c->cap;
	c->len--;
}

/* With c locked: try to complete a send without waiting. */
static bool dx_send_now(dx_chan *c, const void *elem) {
	if (c->closed) {
		dx_lock_nop(&c->mu);
		dx_panic_cstr("send on closed channel");
	}
	dx_waiter *r = dx_wq_claim(&c->recvq, &c->recvq_tail);
	if (r) {
		memcpy(r->elem, elem, c->elem);
		r->ok = true;
		dx_ready(r->task);
		return true;
	}
	if (c->cap > 0 && c->len < c->cap) {
		dx_chan_put(c, elem);
		return true;
	}
	return false;
}

/* With c locked: try to complete a receive without waiting. Returns 1
 * with a value, -1 when closed and drained, 0 when it would wait. */
static int dx_recv_now(dx_chan *c, void *out) {
	if (c->len > 0) {
		dx_chan_take(c, out);
		/* Make room for a parked sender. */
		dx_waiter *s = dx_wq_claim(&c->sendq, &c->sendq_tail);
		if (s) {
			dx_chan_put(c, s->elem);
			s->ok = true;
			dx_ready(s->task);
		}
		return 1;
	}
	dx_waiter *s = dx_wq_claim(&c->sendq, &c->sendq_tail);
	if (s) {
		memcpy(out, s->elem, c->elem);
		s->ok = true;
		dx_ready(s->task);
		return 1;
	}
	if (c->closed) return -1;
	return 0;
}

static int dx_select_in(dx_sel_case *cases, int n, bool has_default, dx_chan *stop);

void dx_chan_send(dx_chan *c, const void *elem) {
	dx_lock_nop(&c->mu);
	if (dx_send_now(c, elem)) {
		dx_lock_nop(&c->mu);
		return;
	}
	dx_task *t = dx_current();
	if (t->stop != NULL && t->stop != c) {
		/* In a task scope: the send waits on the scope's stop too, and
		 * when that comes first drops its value and returns. */
		dx_sel_case sc = { c, 1, (void *)elem, false };
		if (dx_select_in(&sc, 1, false, t->stop) == 1 && c->drop_elem) c->drop_elem((void *)elem);
		return;
	}
	dx_waiter w = { t, (void *)elem, NULL, 0, false, NULL };
	dx_wq_push(&c->sendq, &c->sendq_tail, &w);
	dx_lock_t *mu = &c->mu;
	dx_park(DX_WAIT_CHAN_SEND, c, &mu, 1);
	if (!w.ok) dx_panic_cstr("send on closed channel");
}

bool dx_chan_recv(dx_chan *c, void *out) {
	dx_lock_nop(&c->mu);
	int r = dx_recv_now(c, out);
	if (r != 0) {
		dx_lock_nop(&c->mu);
		return r > 0;
	}
	dx_task *t = dx_current();
	if (t->stop != NULL && t->stop != c) {
		/* In a task scope: the stop yields None, as a closed channel. */
		dx_sel_case sc = { c, 0, out, false };
		return dx_select_in(&sc, 1, false, t->stop) == 0 && sc.ok;
	}
	dx_waiter w = { t, out, NULL, 0, false, NULL };
	dx_wq_push(&c->recvq, &c->recvq_tail, &w);
	dx_lock_t *mu = &c->mu;
	dx_park(DX_WAIT_CHAN_RECV, c, &mu, 1);
	return w.ok;
}

bool dx_chan_try_send(dx_chan *c, const void *elem) {
	dx_lock_nop(&c->mu);
	bool ok = dx_send_now(c, elem);
	dx_lock_nop(&c->mu);
	return ok;
}

int dx_chan_try_recv(dx_chan *c, void *out) {
	dx_lock_nop(&c->mu);
	int r = dx_recv_now(c, out);
	dx_lock_nop(&c->mu);
	return r;
}

void dx_chan_close(dx_chan *c) {
	dx_lock_nop(&c->mu);
	c->closed = true;
	dx_waiter *w;
	while ((w = dx_wq_claim(&c->recvq, &c->recvq_tail)) != NULL) {
		w->ok = false;
		dx_ready(w->task);
	}
	while ((w = dx_wq_claim(&c->sendq, &c->sendq_tail)) != NULL) {
		w->ok = false;
		dx_ready(w->task);
	}
	dx_lock_nop(&c->mu);
}

void dx_chan_drop(dx_chan *c) {
	if (!dx_dec(&c->hdr)) return;
	if (c->drop_elem != NULL) {
		while (c->len > 0) {
			char tmp[256];
			void *p = c->elem <= sizeof tmp ? (void *)tmp : dx_xmalloc(c->elem);
			dx_chan_take(c, p);
			c->drop_elem(p);
			if (p != (void *)tmp) free(p);
		}
	}
	dx_lock_nop(&c->mu);
	if (c->wipe && c->buf != NULL) dx_rt_wipe(c->buf, c->elem * c->cap);
	free(c->buf);
	free(c);
}


/* The channels of a select in address order, the one total order every
 * select locks its channels in, so that two selects over the same ones
 * never wait on each other; equal ones end up side by side, for the
 * caller to take once. A select has the channels of its arms, which
 * the program's text writes, and its stop channel: a handful, sorted in
 * place by insertion, which links no qsort into a page (docs/web-page-
 * size.md). */
static void dx_sort_chans(dx_chan **a, int n) {
	for (int i = 1; i < n; i++) {
		dx_chan *c = a[i];
		int j = i;
		while (j > 0 && (uintptr_t)a[j - 1] > (uintptr_t)c) {
			a[j] = a[j - 1];
			j--;
		}
		a[j] = c;
	}
}

/* dx_select_in chooses among the cases, and when stop is not NULL waits
 * on it beside them: a receive judged after every case, so a case that
 * is ready wins, which returns n when it fires. What a send to stop
 * left there is dropped. */
static int dx_select_in(dx_sel_case *cases, int n, bool has_default, dx_chan *stop) {
	int nc = n + (stop != NULL);
	if (nc == 0) {
		if (has_default) return -1;
		dx_park(DX_WAIT_FOREVER, NULL, NULL, 0); /* blocks forever, as in Go */
		return -1;
	}
	char tmp[64];
	void *sbuf = stop == NULL || stop->elem <= sizeof tmp ? (void *)tmp : dx_xmalloc(stop->elem);
	/* A few cases, as a receive or a send in a scope makes, need no
	 * allocation. */
	dx_chan *lbuf[4];
	dx_waiter wbuf[4];
	dx_lock_t *mbuf[4];
	bool small = nc <= 4;
	/* Lock every channel once, in address order, so readiness is judged
	 * atomically and the park cannot miss a wake-up. */
	dx_chan **locks = small ? lbuf : dx_xmalloc(sizeof(dx_chan *) * (dx_size)nc);
	int nl = 0;
	for (int i = 0; i < n; i++) locks[nl++] = cases[i].c;
	if (stop != NULL) locks[nl++] = stop;
	dx_sort_chans(locks, nl);
	int m = 0;
	for (int i = 0; i < nl; i++)
		if (m == 0 || locks[m - 1] != locks[i]) locks[m++] = locks[i];
	nl = m;
	for (int i = 0; i < nl; i++) dx_lock_nop(&locks[i]->mu);

	int start = n > 1 ? (int)(dx_rand() % (uint32_t)n) : 0;
	for (int k = 0; k < n; k++) {
		int i = (start + k) % n;
		dx_sel_case *sc = &cases[i];
		if (sc->dir == 1) {
			if (sc->c->closed) {
				for (int j = 0; j < nl; j++) dx_lock_nop(&locks[j]->mu);
				if (!small) free(locks);
				if (sbuf != tmp) free(sbuf);
				dx_panic_cstr("send on closed channel");
			}
			if (dx_send_now(sc->c, sc->elem)) {
				for (int j = 0; j < nl; j++) dx_lock_nop(&locks[j]->mu);
				if (!small) free(locks);
				if (sbuf != tmp) free(sbuf);
				return i;
			}
		} else {
			int r = dx_recv_now(sc->c, sc->elem);
			if (r != 0) {
				sc->ok = r > 0;
				for (int j = 0; j < nl; j++) dx_lock_nop(&locks[j]->mu);
				if (!small) free(locks);
				if (sbuf != tmp) free(sbuf);
				return i;
			}
		}
	}
	int r = stop != NULL ? dx_recv_now(stop, sbuf) : 0;
	if (r != 0 || has_default) {
		for (int j = 0; j < nl; j++) dx_lock_nop(&locks[j]->mu);
		if (!small) free(locks);
		if (r > 0 && stop->drop_elem) stop->drop_elem(sbuf);
		if (sbuf != tmp) free(sbuf);
		return r != 0 ? n : -1;
	}
	/* Nothing ready: wait on all of them. */
	dx_sel sel = { 0, -1 };
	/* Both taken before the first waiter is queued: out of memory after
	 * it would panic with waiters of a dead frame on the channels, as
	 * the hosted select did (#2103). */
	dx_waiter *ws = small ? wbuf : dx_xcalloc((dx_size)nc, sizeof *ws);
	dx_lock_t **mus = small ? mbuf : dx_xmalloc(sizeof(dx_lock_t *) * (dx_size)nl);
	if (small) memset(wbuf, 0, sizeof wbuf);
	dx_task *t = dx_current();
	for (int i = 0; i < nc; i++) {
		dx_chan *c = i < n ? cases[i].c : stop;
		ws[i].task = t;
		ws[i].elem = i < n ? cases[i].elem : sbuf;
		ws[i].sel = &sel;
		ws[i].index = i;
		if (i < n && cases[i].dir == 1) dx_wq_push(&c->sendq, &c->sendq_tail, &ws[i]);
		else dx_wq_push(&c->recvq, &c->recvq_tail, &ws[i]);
	}
	for (int j = 0; j < nl; j++) mus[j] = &locks[j]->mu;
	dx_park(DX_WAIT_SELECT, (void *)(uintptr_t)n, mus, nl);
	/* Woken: one case fired. Withdraw the other waiters. */
	for (int j = 0; j < nl; j++) dx_lock_nop(&locks[j]->mu);
	int chosen = sel.index;
	for (int i = 0; i < nc; i++) {
		if (i == chosen) continue;
		dx_chan *c = i < n ? cases[i].c : stop;
		if (i < n && cases[i].dir == 1) dx_wq_remove(&c->sendq, &c->sendq_tail, &ws[i]);
		else dx_wq_remove(&c->recvq, &c->recvq_tail, &ws[i]);
	}
	for (int j = 0; j < nl; j++) dx_lock_nop(&locks[j]->mu);
	bool ok = ws[chosen].ok;
	if (!small) free(mus);
	if (!small) free(locks);
	if (!small) free(ws);
	if (chosen == n && ok && stop->drop_elem) stop->drop_elem(sbuf);
	if (sbuf != tmp) free(sbuf);
	if (chosen == n) return n;
	if (cases[chosen].dir == 1) {
		if (!ok) dx_panic_cstr("send on closed channel");
	} else {
		cases[chosen].ok = ok;
	}
	return chosen;
}

/* A select that would wait in a task scope waits on the scope's stop
 * too, unless one of its cases receives from it (task.done()). When the
 * stop comes first, the select takes its first receive, as from a
 * closed channel, or with only sends its first send, whose value is
 * dropped as a plain send's is: a select always takes a case. One with
 * no case at all waits for ever, cancelled or not. */
int dx_select(dx_sel_case *cases, int n, bool has_default) {
	dx_chan *stop = has_default || n == 0 ? NULL : dx_current()->stop;
	for (int i = 0; stop != NULL && i < n; i++)
		if (cases[i].dir == 0 && cases[i].c == stop) stop = NULL;
	int r = dx_select_in(cases, n, has_default, stop);
	if (stop == NULL || r != n) return r;
	for (int i = 0; i < n; i++) {
		if (cases[i].dir != 0) continue;
		cases[i].ok = false;
		return i;
	}
	if (cases[0].c->drop_elem) cases[0].c->drop_elem(cases[0].elem);
	return 0;
}

dx_wg *dx_wg_new(void) {
	dx_wg *w = dx_xmalloc(sizeof *w);
	dx_hdr_init(&w->hdr);
	dx_lock_nop(&w->mu);
	w->count = 0;
	w->head = w->tail = NULL;
	return w;
}

/* Refused before it changes anything, as deox.c's (#2102). */
void dx_wg_add(dx_wg *w, dx_int n) {
	dx_lock_nop(&w->mu);
	if (w->count + n < 0) {
		dx_lock_nop(&w->mu);
		dx_panic_cstr("wait group count went negative");
	}
	w->count += n;
	if (w->count == 0) {
		dx_waiter *x;
		while ((x = dx_wq_claim(&w->head, &w->tail)) != NULL) dx_ready(x->task);
	}
	dx_lock_nop(&w->mu);
}

void dx_wg_wait(dx_wg *w) {
	dx_lock_nop(&w->mu);
	if (w->count == 0) {
		dx_lock_nop(&w->mu);
		return;
	}
	dx_waiter x = { dx_current(), NULL, NULL, 0, false, NULL };
	dx_wq_push(&w->head, &w->tail, &x);
	dx_lock_t *mu = &w->mu;
	dx_park(DX_WAIT_WG, w, &mu, 1);
}

void dx_wg_free(dx_wg *w) {
	dx_lock_nop(&w->mu);
	free(w);
}

/* A mutex on one thread: taken, or the task waits its turn, in order. */
static void dx_held_poison(const char *msg, size_t len);

void dx_mutex_init(dx_mutex *m) {
	/* The panic's walk, linked with the first mutex (deox_free.c). */
	dx_held_walk = dx_held_poison;
	m->state = 0;
	m->head = m->tail = NULL;
	m->poison = NULL;
	m->held_next = NULL;
}

void dx_mutex_lock(dx_mutex *m) {
#ifdef DX_SIM
	dx_sim_yield_point();
#endif
	if (m->state == 0) {
		m->state = 1;
		return;
	}
	dx_waiter w = { dx_wasm_cur, NULL, NULL, 0, false, NULL };
	if (m->tail) m->tail->next = &w;
	else m->head = &w;
	m->tail = &w;
	dx_wasm_park();
	/* Handed over by the unlock: the mutex is this task's. */
}

void dx_mutex_unlock(dx_mutex *m) {
	dx_waiter *w = m->head;
	if (w == NULL) {
		m->state = 0;
	} else {
		m->head = w->next;
		if (m->tail == w) m->tail = NULL;
		dx_ready(w->task);
	}
#ifdef DX_SIM
	dx_sim_yield_point();
#endif
}

/* What a poisoned mutex panics with (#2105), as a hosted one's
 * (deox.c, dx_mutex_poison_keep): the first panic's message after a
 * head, copied, or with no memory for it a fixed text. */
static const char dx_poison_head[] = "poisoned mutex: a function panicked holding its lock: ";
static const char dx_poison_fixed[] = "poisoned mutex: a function panicked holding its lock, and its message could not be kept";

void dx_mutex_destroy(dx_mutex *m) {
	if (m->poison != NULL && m->poison != dx_poison_fixed) dx_free(m->poison);
}

/* Set by a poisoned lock's panic (dx_mutex_poisoned) for the walk that
 * panic runs next: that panic's message is a mark already. */
static bool dx_poison_carried;

static char *dx_mutex_poison_keep(const char *msg, size_t len, bool carried) {
	size_t head = sizeof dx_poison_head - 1;
	/* The panic is itself a poisoned lock's (dx_mutex_poisoned), a
	 * waiter's that held another mutex: its message is the mark, which
	 * names the first panic already, and is kept as it is, the fixed
	 * text as the fixed text. Known by the runtime's own flag, not by
	 * the text, which a program's panic may read like (#2105). */
	if (carried) {
		if (len == sizeof dx_poison_fixed - 1 && __builtin_memcmp(msg, dx_poison_fixed, len) == 0) return (char *)dx_poison_fixed;
		head = 0;
	}
	char *p = len > (size_t)-1 - head - 1 ? NULL : dx_malloc(head + len + 1);
	if (p == NULL) return (char *)dx_poison_fixed;
	__builtin_memcpy(p, dx_poison_head, head);
	__builtin_memcpy(p + head, msg, len);
	p[head + len] = 0;
	return p;
}

/* A panic's first act (deox_free.c, dx_unwind): the running task's
 * mutexes held through lock or get, poisoned and released, innermost
 * first; a waiter given one wakes to the mark. */
static void dx_held_poison(const char *msg, size_t len) {
	bool carried = dx_poison_carried;
	dx_poison_carried = false;
	dx_mutex **hp = dx_held_slot;
	dx_mutex *m = *hp;
	*hp = NULL;
	while (m != NULL) {
		dx_mutex *next = m->held_next;
		m->held_next = NULL;
		if (m->poison == NULL) m->poison = dx_mutex_poison_keep(msg, len, carried);
		dx_mutex_unlock(m);
		m = next;
	}
}

/* A lock that took a poisoned mutex: handed to the next waiter, and a
 * panic with the message, copied first to this frame, which outlives
 * the cleanups: the host is told after them, and a cleanup may drop the
 * mutex's last handle. As long as dx_panic_unwinding keeps. */
__attribute__((noreturn, noinline, cold)) void dx_mutex_poisoned(dx_mutex *m) {
	char msg[sizeof dx_panic_unwinding + 1];
	size_t n = __builtin_strlen(m->poison);
	if (n > sizeof dx_panic_unwinding) n = sizeof dx_panic_unwinding;
	__builtin_memcpy(msg, m->poison, n);
	msg[n] = 0;
	dx_mutex_unlock(m);
	dx_poison_carried = true;
	dx_panic_cstr(msg);
}

static void __attribute__((noinline)) dx_wasm_enter(dx_task *t) {
	void (*volatile fn)(void *) = t->fn;
	fn(t->arg);
	/* Whatever cycles the task left are its own to collect, with those
	 * their destructors close in turn, here, where a destructor may
	 * still park (#2047): the main task's too, before the program's
	 * end. */
	dx_wasm_end_collect();
}

/* In a page (dx_web_start, deox_wasi.c) the scheduler never sleeps:
 * the page's event loop is its idle. */
static bool dx_wasm_in_page;

/* The tasks parked on the page, each until the page settles what it
 * waits for (a fetch, dx_web_settle): while there is one, the scheduler
 * with nothing to run waits for the page rather than calling it a
 * deadlock. */
static int dx_wasm_on_page;

/* Whether the scheduler with nothing to run waits for the page: a task
 * waits on it, or JavaScript has a way in (dx_js_ways_in), a live
 * js.Func or an export, which may call at any time and wake one, as C's
 * way in suppresses the report on a system (SPEC §11.16, #2064). A
 * panic's cleanup that waits is the exception: the hosted runtime waits
 * there for good, while a page that did would show nothing of the
 * panic, so it is reported (dx_wasm_deadlock). */
static bool dx_wasm_waits_page(void) {
	if (dx_wasm_on_page > 0) return true;
	return dx_panic_unwinding_len == 0 && (dx_js_ways_in > 0 || &dx_js_exports != NULL);
}

/* What the scheduler returns: the main task has ended, or, in a page,
 * no task is ready and none sleeps, and some wait on the page. Any
 * other value is the nanoseconds until the first sleeper's deadline. */
#define DX_WASM_ENDED (-1)
#define DX_WASM_PAGE (-2)

/* Every task waits on another, and nothing from outside can come:
 * WebAssembly here has no I/O to wait for. */
static __attribute__((noreturn)) void dx_wasm_deadlock(void) {
	if (dx_panic_unwinding_len > 0) {
		/* A panic's cleanup waits (a task group's drop, for tasks that
		 * cannot end): the panic is what to say. Put together by hand:
		 * snprintf would link the C library's printf into every page,
		 * 10 KB gzipped. */
		static const char tail[] = " (and its cleanup waited: every task is waiting, and nothing can wake one)";
		static char msg[sizeof dx_panic_unwinding + sizeof tail];
		size_t n = dx_panic_unwinding_len;
		__builtin_memcpy(msg, dx_panic_unwinding, n);
		__builtin_memcpy(msg + n, tail, sizeof tail - 1);
		dx_host_panic(msg, n + sizeof tail - 1);
	}
#ifdef DX_SIM
	static char msg[128];
	snprintf(msg, sizeof msg, "every task is waiting, and nothing can wake one: a deadlock (DEOX_SCHED=%llu)", (unsigned long long)dx_wsim.seed);
	dx_panic_cstr(msg);
#endif
	dx_panic_cstr("every task is waiting, and nothing can wake one: a deadlock");
}

#ifdef DX_WASM_JSPI
#ifdef DX_SIM
#error "-jspi is for a page, which the simulator does not run"
#endif
/* The scheduler of a -jspi build, which the page drives (deox_host.js):
 * dx_jspi_pick takes the next ready task off the run queue and gives it,
 * or 0 when none is ready; the page then resumes its park, or starts it
 * with dx_jspi_run, either of which makes it the running task
 * (dx_jspi_take), and waits until it parks again or ends. With none
 * ready, dx_jspi_wait says how long to wait: as dx_web_resume does, the
 * nanoseconds until the first sleeper's deadline, or -1 when tasks wait
 * on the page alone. When the main task ends, dx_jspi_run says so, and
 * the page calls dx_jspi_exit. */
int32_t dx_jspi_pick(void) __attribute__((export_name("dx_jspi_pick")));
int32_t dx_jspi_pick(void) {
	/* The page calls in between two tasks' runs, on the module's own
	 * stack: on a task's, its frames would land in that task's stack,
	 * freed if it has ended (dx_jspi_sp). */
	uintptr_t here = dx_wasm_get_sp();
	if (here < (uintptr_t)&__stack_low || here > (uintptr_t)&__stack_high) dx_panic_cstr("the page called into the module on a task's stack, not its own: the stack pointer was not given back between two tasks' runs");
	int64_t now = dx_wasm_sleepers || dx_wasm_ctimers ? dx_now_ns() : 0;
	dx_wasm_wake_sleepers(now);
	dx_wasm_fire_ctimers(now);
	dx_task *t = dx_wasm_runq;
	if (t == NULL) return 0;
	dx_wasm_runq = t->next;
	if (dx_wasm_runq == NULL) dx_wasm_runq_tail = NULL;
	/* Not the running task yet, nor its cleanups, mark, bound, roots,
	 * drops or cells (dx_jspi_take, where it resumes or starts): the
	 * program's until then, for the page may call in from a microtask
	 * queued before the resume. */
	return (int32_t)(uintptr_t)t;
}

int64_t dx_jspi_wait(void) __attribute__((export_name("dx_jspi_wait")));
int64_t dx_jspi_wait(void) {
	if (dx_wasm_sleepers == NULL && dx_wasm_ctimers == NULL) {
		if (dx_wasm_waits_page()) return -1;
		dx_wasm_deadlock();
	}
	int64_t d = dx_wasm_next_wake() - dx_now_ns();
	return d < 0 ? 0 : d;
}

/* Runs the task dx_jspi_pick gave, from its start, on its own stack in
 * linear memory; the page calls it through WebAssembly.promising, so
 * that each park suspends this call alone. 1 when it was the main task,
 * whose end is the program's. */
int32_t dx_jspi_run(int32_t task) __attribute__((export_name("dx_jspi_run")));
int32_t dx_jspi_run(int32_t task) {
	dx_task *t = (dx_task *)(uintptr_t)task;
	t->started = true;
	dx_wasm_set_sp(((uintptr_t)t->stack + DX_WASM_STACK) & ~(uintptr_t)15);
	dx_jspi_take(t);
	dx_wasm_enter(t);
	/* The module's own, not what was current when this run began: that
	 * may be another task's, since ended. */
	dx_wasm_set_sp(dx_jspi_sp);
	dx_jspi_give_back();
	t->done = true;
	if (t == dx_wasm_main) return 1;
	/* Empty: the task's end collected it (dx_wasm_enter) until no root
	 * was left, and only a held box is buffered again by a collection,
	 * while no hold outlives the task's frames (#2052): no box is left
	 * flagged in a list freed here. */
	if (t->roots.roots != NULL) free(t->roots.roots);
	free(t->stack);
	free(t);
	return 0;
}

#else
/* The scheduler: runs the ready tasks in turn until the main task has
 * ended, then returns DX_WASM_ENDED, waking the sleepers whose time has
 * come, and sleeping the thread until the first of them when nothing
 * else can run. In a page it returns instead, with the nanoseconds until
 * that sleeper's deadline, or DX_WASM_PAGE when there is none and tasks
 * wait on the page, and the page calls it again: every task is parked
 * in its own frames, and what the scheduler keeps is in globals. It is
 * left out of Asyncify's instrumentation, so that an unwind ends in it. */
static __attribute__((noinline)) int64_t dx_wasm_schedule(void) {
	uintptr_t sp = dx_wasm_get_sp();
	for (;;) {
		int64_t now = dx_wasm_sleepers || dx_wasm_ctimers ? dx_now_ns() : 0;
		dx_wasm_wake_sleepers(now);
		dx_wasm_fire_ctimers(now);
		dx_task *t = dx_wasm_runq;
		if (t == NULL) {
			if (dx_wasm_sleepers == NULL && dx_wasm_ctimers == NULL) {
				if (dx_wasm_in_page && dx_wasm_waits_page()) return DX_WASM_PAGE;
				dx_wasm_deadlock();
			}
#ifdef DX_SIM
			/* The virtual clock moves to the first sleeper, at once. */
			dx_wsim.now = dx_wasm_next_wake();
			continue;
#endif
			int64_t d = dx_wasm_next_wake() - now;
			if (dx_wasm_in_page) return d;
			struct timespec ts;
			ts.tv_sec = (time_t)(d / 1000000000);
			ts.tv_nsec = (long)(d % 1000000000);
			nanosleep(&ts, NULL);
			continue;
		}
#ifdef DX_SIM
		/* The next task is drawn from the ready ones, in the order they
		 * were readied, by the seed's schedule stream. */
		int n = 0;
		for (dx_task *x = dx_wasm_runq; x != NULL; x = x->next) n++;
		if (n > 1) {
			int i = (int)(dx_wasi_splitmix(&dx_wsim.sched) % (uint64_t)n);
			dx_task **p = &dx_wasm_runq, *prev = NULL;
			for (; i > 0; i--) {
				prev = *p;
				p = &(*p)->next;
			}
			t = *p;
			*p = t->next;
			if (dx_wasm_runq_tail == t) dx_wasm_runq_tail = prev;
			t->next = NULL;
		} else
#endif
		{
			dx_wasm_runq = t->next;
			if (dx_wasm_runq == NULL) dx_wasm_runq_tail = NULL;
		}
		dx_wasm_cur = t;
		/* The task's cleanups and bound for its run, and the caller's
		 * again after it, parked or ended (#2062): the page calls in
		 * between two runs on the module's own stack. */
		dx_pad *pads_before = dx_pads;
		uintptr_t limit_before = dx_stack_limit;
		dx_pads = t->pads;
		dx_scrub_low = t->scrub;
		dx_drops *drops_before = dx_drops_cur;
		dx_drops_cur = &t->drops;
		dx_cells **cells_before = dx_cells_slot;
		dx_cells_slot = &t->cells;
		dx_mutex **held_before = dx_held_slot;
		dx_held_slot = &t->held;
		dx_roots *roots_before = dx_roots_cur;
		dx_roots_cur = &t->roots;
		dx_stack_limit = (uintptr_t)t->stack;
		if (t->started) {
			dx_wasm_set_sp(t->sp);
			dx_wasm_rewinding = 1;
			dx_asyncify_start_rewind(t->frames);
		} else {
			t->started = true;
			dx_wasm_set_sp(((uintptr_t)t->stack + DX_WASM_STACK) & ~(uintptr_t)15);
		}
		dx_wasm_enter(t);
		dx_wasm_set_sp(sp);
		dx_drops_cur = drops_before;
		dx_cells_slot = cells_before;
		dx_held_slot = held_before;
		dx_wasm_cur = &dx_wasm_none;
		dx_stack_limit = limit_before;
		dx_roots_cur = roots_before;
		if (dx_wasm_unwinding) {
			dx_asyncify_stop_unwind();
			dx_wasm_unwinding = 0;
			t->pads = dx_pads;
			t->scrub = dx_scrub_low;
			dx_pads = pads_before;
			dx_scrub_low = 0;
			continue;
		}
		dx_pads = pads_before;
		dx_scrub_low = 0;
		/* Ended. The main task's end is the program's. */
		t->done = true;
		if (t == dx_wasm_main) return DX_WASM_ENDED;
		/* Empty, as at dx_jspi_run's end: dx_wasm_enter collected the
		 * task's roots until none was left, and no hold outlives its
		 * frames (#2052). */
		if (t->roots.roots != NULL) free(t->roots.roots);
		free(t->stack);
		free(t);
	}
}

/* Runs fn(arg) as the main task, and the others as they come, until it
 * returns. */
static void dx_wasm_run_main(void (*fn)(void *), void *arg) {
	dx_wasm_main = dx_task_new(fn, arg);
	dx_ready(dx_wasm_main);
	(void)dx_wasm_schedule();
}
#endif
