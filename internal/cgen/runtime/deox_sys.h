/* What the standard library's system packages (os, time, rand, net,
 * process, ...) call in the runtime: the system as the builtins see it.
 * A hosted build defines all of it in deox.c and the deox_os files; a
 * WebAssembly build (-target wasi/wasm32) defines what WASI has, in
 * deox_wasi.c, and its header includes this as well. */
#ifndef DX_SYS_H
#define DX_SYS_H

#include <time.h>

typedef struct dx_chan dx_chan;

void dx_init(int argc, char **argv);
void dx_print(dx_string s);
void dx_eprint(dx_string s);
void dx_print_text(dx_string s);
void dx_eprint_text(dx_string s);
int dx_rt_std_fd(int which);
/* How many seconds east of UTC local time is at the instant secs of
 * Unix time: what the system's time zone, or TZ, says. */
#if defined(_WIN32)
dx_int dx_rt_local_offset(dx_int secs);
#else
static inline dx_int dx_rt_local_offset(dx_int secs) {
	time_t t = (time_t)secs;
	struct tm tm;
	localtime_r(&t, &tm);
	return (dx_int)tm.tm_gmtoff;
}
#endif
int dx_rt_append(dx_string path, int *fd_out);
int dx_rt_bind_udp(dx_string addr, int *fd_out);
int dx_rt_send_to(int fd, dx_string data, dx_string addr);
int dx_rt_recv_from(int fd, dx_size max, dx_string *out, dx_string *from, dx_chan *stop);
dx_u64 dx_rt_fnv64(dx_string s);
/* What dx_rt_spawn makes of a child's standard stream, besides a
 * descriptor of this process (>= 0), which the child is given a copy
 * of. DX_STREAM_STDOUT is for standard error only: where standard
 * output goes, as `2>&1`. */
#define DX_STREAM_PIPE (-1)
#define DX_STREAM_INHERIT (-2)
#define DX_STREAM_NULL (-3)
#define DX_STREAM_STDOUT (-4)
int dx_rt_spawn(dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, const int streams[3], int *pid, int fds[3]);
int dx_rt_pipe(int fds[2]);
int dx_rt_wait(int pid, dx_int *status);
int dx_rt_kill(int pid, int signo);
void dx_rt_signal_notify(int signo, dx_chan *c, uint32_t tag);
/* BEGIN pty and terminal (std/pty, std/term): see the block of the
 * same name in deox.c. */
int dx_rt_pty_open(int *master_fd);
int dx_rt_pty_name(int master_fd, dx_string *name);
int dx_rt_pty_spawn(dx_string slave, dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, int rows, int cols, int *pid);
int dx_rt_term_get_size(int fd, int *rows, int *cols);
int dx_rt_term_set_size(int fd, int rows, int cols);
int dx_rt_term_isatty(int fd);
int dx_rt_term_get(int fd, dx_string *saved);
int dx_rt_term_set(int fd, dx_string saved);
int dx_rt_term_raw(int fd);
int dx_rt_term_echo(int fd, int on);
int dx_rt_term_winch(void);
/* END pty and terminal */
dx_u64 dx_rt_entropy(void);
dx_u64 dx_rt_splitmix(dx_u64 *state);
/* n bytes from the operating system's cryptographic generator; ends the
 * program when it fails. */
dx_string dx_rt_random_bytes(dx_size n);

/* Zeros n bytes at p; the store is never optimised away. */
void dx_rt_wipe(void *p, dx_size n);
/* Marks n bytes at p undefined for Valgrind's Memcheck, which then
 * reports a branch or an address that depends on them, and defined
 * again (std/internal/ct, docs/assurance.md). Nothing outside Valgrind. */
void dx_rt_ct_poison(const void *p, dx_size n);
void dx_rt_ct_unpoison(const void *p, dx_size n);
bool dx_rt_parse_int_base(dx_string s, dx_int base, dx_int *out);
bool dx_rt_parse_float(dx_string s, dx_f64 *out);
int dx_rt_stat(dx_string path, bool follow, dx_size *size, bool *is_dir, bool *is_file, bool *is_link, dx_int *mtime, dx_int *mode);
/* Each 0, else errno. */
int dx_rt_set_modified(dx_string path, dx_int ns);
int dx_rt_symlink(dx_string target, dx_string link);
int dx_rt_read_link(dx_string path, dx_string *out);
int dx_rt_link(dx_string from, dx_string to);
int dx_rt_truncate(dx_string path, dx_size size);
int dx_rt_list_dir(dx_string path, dx_list_raw *out);
int dx_rt_mkdir(dx_string path);
int dx_rt_rmdir(dx_string path);
int dx_rt_chmod(dx_string path, dx_int mode);            /* 0 ok, else errno */
int dx_rt_rename(dx_string from, dx_string to);
int dx_rt_chdir(dx_string path);
dx_string dx_rt_cwd(void);
/* wasi in a page (std/web): the page's fetch. 0, else errno. */
int dx_rt_web_fetch(dx_string method, dx_string url, dx_string content_type, dx_string body, dx_int *status, dx_string *out);
extern int dx_argc;
extern char **dx_argv;

/* Readiness: a task that would block on a descriptor parks until the
 * poller reports it ready. Regular files are always ready and are read
 * with plain calls. */
enum { DX_WAIT_READ = 1, DX_WAIT_WRITE = 2 };
int dx_wait_fd(int fd, int events); /* 0, or errno */
/* As dx_wait_fd, but also returns ECANCELED when stop (a channel, or
 * NULL for none) receives or closes first. */
int dx_wait_fd_or(int fd, int events, dx_chan *stop);

/* net builtins: every call retries after parking on EAGAIN. All return 0
 * or an errno. */
int dx_rt_listen(dx_string addr, int *fd_out);
/* The blocking calls take a stop channel (NULL for none): when it
 * receives or closes before the descriptor is ready, they return
 * ECANCELED. */
int dx_rt_accept(int lfd, int *fd_out, dx_chan *stop);
bool dx_rt_errno_temporary(int e);
bool dx_sleep_or(int64_t ns, dx_chan *stop); /* true when the time passed, false when stop fired */
/* A timer that sends a unit on ch after ns, then every period when not
 * 0, with no task behind it (time.after, Timer, Ticker). An owned one is
 * stopped with dx_timer_chan_stop, as often as wanted, and given back
 * once with release. */
void *dx_timer_chan_start(int64_t ns, int64_t period, dx_chan *ch, bool owned);
void dx_timer_chan_stop(void *timer, bool release);
int dx_rt_dial(dx_string addr, int *fd_out, dx_chan *stop);
int dx_rt_read(int fd, dx_size max, dx_string *out, dx_chan *stop); /* empty at end of stream, or for max 0 */
int dx_rt_write(int fd, dx_string data, dx_chan *stop);
dx_string dx_rt_local_addr(int fd);
/* runtime/sim: the bounds of the simulated network's latencies, in
 * nanoseconds; nothing outside the simulator. */
void dx_rt_sim_latency(int64_t lo, int64_t hi);
void dx_rt_sim_net_faults(double reset, double partial_read, double loss);
void dx_rt_sim_partition(dx_string a, dx_string b);
void dx_rt_sim_heal(void);
void dx_rt_sim_disk(double error, double short_write, double fsync);
bool dx_rt_sim_buggify(void); /* false outside the simulator */
dx_int dx_rt_sim_host_enter(dx_string name); /* returns the host to give back to _leave */
void dx_rt_sim_host_leave(dx_int old);

/* os: positioned I/O, metadata, locks, directories (deox.c keeps them in
 * one block). Each returns 0, else errno. */
typedef struct dx_stat_info {
	dx_size size;
	bool is_dir, is_file, is_link;
	dx_int modified, accessed, changed; /* nanoseconds since the Unix epoch */
	dx_int mode, uid, gid, nlink, block_size;
	dx_u64 inode, device;
	dx_size allocated; /* bytes of storage, st_blocks * 512 */
} dx_stat_info;
/* fd >= 0 describes that open file and path is ignored. */
int dx_rt_stat_full(dx_string path, int fd, bool follow, dx_stat_info *out);
int dx_rt_open_with(dx_string path, bool rd, bool wr, bool append, bool create, bool create_new, bool trunc, dx_int mode, int *fd_out);
int dx_rt_seek(int fd, dx_offset offset, int whence, dx_u64 *pos); /* whence: 0 start, 1 current, 2 end */
int dx_rt_pread(int fd, dx_size max, dx_u64 offset, dx_string *out); /* short only at the end of the file */
int dx_rt_pwrite(int fd, dx_string data, dx_u64 offset);
int dx_rt_ftruncate(int fd, dx_u64 len);
int dx_rt_fsync(int fd, bool data_only);
int dx_rt_flock(int fd, int op, bool *got); /* op: 0 unlock, 1 shared, 2 exclusive; never waits */
int dx_rt_chown(dx_string path, dx_int uid, dx_int gid, bool follow); /* -1 keeps an id */
int dx_rt_mkfifo(dx_string path, dx_int mode);
int dx_rt_mkdir_new(dx_string path, dx_int mode); /* EEXIST when something is there */
int dx_rt_read_dir(dx_string path, dx_list_raw *names, dx_list_raw *kinds); /* sorted by name; kinds are bytes */
int dx_rt_sync_dir(dx_string path);

/* os and strings builtins (layout-independent helpers) */
int dx_rt_open(dx_string path, int *fd_out);           /* 0 ok, else errno */
int dx_rt_create(dx_string path, int *fd_out);         /* truncate or create, 0 ok, else errno */
int dx_rt_write_all(int fd, dx_string data);           /* 0 ok, else errno */
int dx_rt_remove(dx_string path);                      /* 0 ok, else errno */
bool dx_rt_getenv(dx_string name, dx_string *out);
bool dx_rt_parse_int(dx_string s, dx_int *out);
int dx_rt_read_all(int fd, dx_string *out, dx_chan *stop); /* 0 ok, else errno */
void dx_rt_close(int fd);
void dx_rt_close_write(int fd);

#endif /* DX_SYS_H */
