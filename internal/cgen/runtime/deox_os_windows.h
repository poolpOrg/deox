/* deoxlang runtime: Windows, first half (deox_os.h includes it).
 *
 * deox.c is written against POSIX, and on Windows it stays so: this file
 * gives it the POSIX calls it makes, over Win32. A descriptor is a
 * number in a table of the runtime's own (deox_os_windows.c), which
 * holds a file handle, a pipe, a console or a socket; read, write and
 * close go by what the number holds, paths are UTF-8 and become
 * UTF-16, and every failure is reported in errno with the code POSIX
 * gives it. The names are rebound with macros, here and only here, so
 * that the text of deox.c does not have to say which system it is on.
 *
 * Built with mingw-w64 (gcc or clang); the threads are winpthreads',
 * which every mingw-w64 distribution carries. */
#ifndef DX_OS_WINDOWS_H
#define DX_OS_WINDOWS_H

#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <sched.h>

/* ------------------------------------------------------------------ */
/* The processor                                                       */

#define DX_SYM(x) #x

#if !defined(__x86_64__)
#error "deoxlang runtime: on Windows only x86-64 is supported (the context switch for arm64 is not written)"
#endif

/* What a task that is not running keeps: the registers the Windows x64
 * convention says a call preserves (which include rdi, rsi and xmm6 to
 * xmm15), the stack pointer, and the three words of the thread's
 * information block that say where the current stack is. Windows
 * reads those when it looks for exception handlers and when it grows
 * a thread's stack, so they go wherever the stack pointer goes. */
typedef struct dx_ctx {
	uint64_t rbx, rbp, rdi, rsi, r12, r13, r14, r15; /* 0..56 */
	uint64_t rsp;                                    /* 64    */
	uint64_t stack_base;                             /* 72: gs:[0x08], the highest address */
	uint64_t stack_limit;                            /* 80: gs:[0x10], the lowest committed */
	uint64_t stack_dealloc;                          /* 88: gs:[0x1478], the lowest reserved */
	uint8_t xmm[160];                                /* 96: xmm6..xmm15 */
} dx_ctx;

#define DX_CTX_SP(c) ((uintptr_t)(c)->rsp)

static inline void dx_ctx_init(dx_ctx *c, void *stack, size_t size, uintptr_t top, void (*entry)(void)) {
	/* The entry finds a return address at the stack pointer and, above
	 * it, the 32 bytes every Windows x64 function may use of its
	 * caller's frame. */
	uint64_t *sp = (uint64_t *)(top - 48);
	sp[0] = (uint64_t)(uintptr_t)entry; /* popped by ret */
	sp[1] = 0;                          /* fake return address */
	c->rsp = (uint64_t)(uintptr_t)sp;
	c->stack_base = (uint64_t)(uintptr_t)stack + size;
	c->stack_limit = (uint64_t)(uintptr_t)stack;
	c->stack_dealloc = (uint64_t)(uintptr_t)stack;
}

/* ------------------------------------------------------------------ */
/* What the runtime's optional hooks are here (deox_os.h)                */

#define DX_OS_RANDOM 1
#define DX_OS_BACKTRACE 1
#define DX_OS_DLADDR 1
#define DX_OS_NO_PROFILER 1
#define DX_OS_NO_VALGRIND 1
#define DX_OS_POLL_REARM 1

static void dx_os_random(unsigned char *buf, size_t n);
static int dx_os_backtrace(void **pcs, int max);

/* The DWARF line table of the program, for deox.c's reader of it. */
#define DX_OS_BT_LINES 1
typedef struct dx_bt_image {
	const uint8_t *line, *line_str, *debug_str;
	size_t linesz, line_strsz, debug_strsz;
} dx_bt_image;
static bool dx_os_bt_image(dx_bt_image *im, uintptr_t *bias);

typedef struct dx_w_dl_info {
	const char *dli_sname;
	void *dli_saddr;
} dx_w_dl_info;
static int dx_w_dladdr(const void *addr, dx_w_dl_info *info);
#define Dl_info dx_w_dl_info
#define dladdr dx_w_dladdr

/* ------------------------------------------------------------------ */
/* POSIX, as far as deox.c uses it                                       */

#define O_NONBLOCK 0x100000
#define O_CLOEXEC 0x200000 /* every handle the runtime makes is kept from children */
#ifndef O_NOFOLLOW
#define O_NOFOLLOW 0x400000
#endif
#ifndef O_DIRECTORY
#define O_DIRECTORY 0x800000
#endif
#ifndef O_SYNC
#define O_SYNC 0x1000000
#endif
#ifndef O_DSYNC
#define O_DSYNC O_SYNC
#endif
#ifndef LOCK_SH
#define LOCK_SH 1
#define LOCK_EX 2
#define LOCK_NB 4
#define LOCK_UN 8
#endif
#define F_GETFD 1
#define F_SETFD 2
#define F_GETFL 3
#define F_SETFL 4
#define FD_CLOEXEC 1
#ifndef S_IFLNK
#define S_IFLNK 0xA000
#endif
#ifndef S_IFSOCK
#define S_IFSOCK 0xC000
#endif
#ifndef S_ISLNK
#define S_ISLNK(m) (((m) & S_IFMT) == S_IFLNK)
#endif
#ifndef S_ISSOCK
#define S_ISSOCK(m) (((m) & S_IFMT) == S_IFSOCK)
#endif
#define AT_FDCWD (-100)
#define AT_SYMLINK_NOFOLLOW 0x100
#define UTIME_OMIT ((1L << 30) - 2L)

/* What Windows has of a file's record. There are no owners: the ids
 * are -1, which is no id, and not 0, which is root's. The inode is the file's index on its volume and the device
 * the volume's serial number, which together name a file as the two
 * do on POSIX; both are 0 for a file described by its directory entry
 * alone. st_ctim is when the file was created, which is what Windows
 * keeps where POSIX keeps the last change of the record. */
typedef struct dx_w_stat {
	int64_t st_size;
	unsigned st_mode;
	unsigned st_nlink;
	int st_uid, st_gid;
	uint64_t st_ino, st_dev;
	int64_t st_blocks;
	int st_blksize;
	struct timespec st_mtim, st_atim, st_ctim;
} dx_w_stat_t;
#undef st_atime
#undef st_mtime
#undef st_ctime
#define st_atime st_atim.tv_sec
#define st_mtime st_mtim.tv_sec
#define st_ctime st_ctim.tv_sec

#ifndef DT_UNKNOWN
#define DT_UNKNOWN 0
#define DT_FIFO 1
#define DT_CHR 2
#define DT_DIR 4
#define DT_BLK 6
#define DT_REG 8
#define DT_LNK 10
#define DT_SOCK 12
#endif

typedef struct dx_w_dirent {
	unsigned char d_type;
	char d_name[MAX_PATH * 4 + 4]; /* UTF-8 */
} dx_w_dirent;
typedef struct dx_w_dir dx_w_dir;

static int dx_w_open(const char *path, int flags, ...);
static int dx_w_close(int fd);
static ssize_t dx_w_read(int fd, void *p, size_t n);
static ssize_t dx_w_write(int fd, const void *p, size_t n);
static int dx_w_dup(int fd);
static int dx_w_fcntl(int fd, int cmd, ...);
static int dx_w_fstat(int fd, dx_w_stat_t *st);
static int dx_w_stat(const char *path, dx_w_stat_t *st);
static int dx_w_lstat(const char *path, dx_w_stat_t *st);
static dx_w_dir *dx_w_opendir(const char *path);
static dx_w_dirent *dx_w_readdir(dx_w_dir *d);
static int dx_w_closedir(dx_w_dir *d);
static int dx_w_mkdir(const char *path, int mode);
static int dx_w_chmod(const char *path, int mode);
static int dx_w_utimensat(int dirfd, const char *path, const struct timespec ts[2], int flags);
static int dx_w_symlink(const char *target, const char *link);
static ssize_t dx_w_readlink(const char *path, char *buf, size_t cap);
static int dx_w_link(const char *from, const char *to);
static int dx_w_truncate(const char *path, int64_t size);
static int dx_w_rmdir(const char *path);
static int dx_w_rename(const char *from, const char *to);
static int dx_w_unlink(const char *path);
static int dx_w_chdir(const char *path);
static char *dx_w_getcwd(char *buf, size_t cap);
static char *dx_w_getenv(const char *name);
static const char *dx_w_strerror(int code);
static int dx_w_clock_gettime(int clock, struct timespec *ts);
/* The end of a panic. The C runtime's abort may add words of its own
 * after the panic's and may ask Windows to report a crash; this ends
 * the process with abort's exit status, 3, and nothing else. */
__attribute__((noreturn)) static void dx_w_abort(void);

/* Calls on open files that deox.c makes or may come to make. One that is
 * not used yet is no fault. */
#define DX_W_SPARE __attribute__((unused))
DX_W_SPARE static int64_t dx_w_lseek(int fd, int64_t off, int whence);
DX_W_SPARE static ssize_t dx_w_pread(int fd, void *p, size_t n, int64_t off);
DX_W_SPARE static ssize_t dx_w_pwrite(int fd, const void *p, size_t n, int64_t off);
DX_W_SPARE static int dx_w_ftruncate(int fd, int64_t size);
DX_W_SPARE static int dx_w_fsync(int fd);
DX_W_SPARE static int dx_w_flock(int fd, int op);
DX_W_SPARE static int dx_w_futimens(int fd, const struct timespec ts[2]);
DX_W_SPARE static int dx_w_isatty(int fd);
DX_W_SPARE static int dx_w_mkstemp(char *name);
/* Windows has no owners of files to change and no named pipes in the
 * file system: ENOSYS. */
DX_W_SPARE static int dx_w_chown(const char *path, unsigned uid, unsigned gid);
DX_W_SPARE static int dx_w_fchown(int fd, unsigned uid, unsigned gid);
DX_W_SPARE static int dx_w_mkfifo(const char *path, int mode);

static int dx_w_socket(int family, int type, int proto);
static int dx_w_bind(int fd, const struct sockaddr *sa, socklen_t len);
static int dx_w_listen(int fd, int backlog);
static int dx_w_accept(int fd, struct sockaddr *sa, socklen_t *len);
static int dx_w_connect(int fd, const struct sockaddr *sa, socklen_t len);
static int dx_w_getsockopt(int fd, int level, int name, void *val, socklen_t *len);
static int dx_w_setsockopt(int fd, int level, int name, const void *val, socklen_t len);
static int dx_w_getsockname(int fd, struct sockaddr *sa, socklen_t *len);
static int dx_w_shutdown(int fd, int how);
static int dx_w_getpeername(int fd, struct sockaddr *sa, socklen_t *len);
static ssize_t dx_w_sendto(int fd, const void *p, size_t n, int flags, const struct sockaddr *sa, socklen_t len);
static ssize_t dx_w_recvfrom(int fd, void *p, size_t n, int flags, struct sockaddr *sa, socklen_t *len);

/* There are no signals to keep from a thread. */
typedef int dx_w_sigset_t;
#define sigset_t dx_w_sigset_t
#define sigfillset(set) ((void)(*(set) = 0))
static inline int dx_w_sigmask(int how, const dx_w_sigset_t *set, dx_w_sigset_t *old) {
	(void)how;
	(void)set;
	if (old != NULL) *old = 0;
	return 0;
}
#undef pthread_sigmask
#define pthread_sigmask dx_w_sigmask
#ifndef SIG_BLOCK
#define SIG_BLOCK 0
#endif
#ifndef SIG_SETMASK
#define SIG_SETMASK 2
#endif

/* deox_os_windows.c takes every one of these back before it calls the
 * system: keep the two lists the same. */
#define open dx_w_open
#define close dx_w_close
#define read dx_w_read
#define write dx_w_write
#define dup dx_w_dup
#define fcntl dx_w_fcntl
#define fstat dx_w_fstat
#define stat dx_w_stat
#define lstat dx_w_lstat
#define DIR dx_w_dir
#define dirent dx_w_dirent
#define opendir dx_w_opendir
#define readdir dx_w_readdir
#define closedir dx_w_closedir
#define mkdir dx_w_mkdir
#define chmod dx_w_chmod
#define utimensat dx_w_utimensat
#define symlink dx_w_symlink
#define readlink dx_w_readlink
#define link dx_w_link
#define truncate dx_w_truncate
#define rmdir dx_w_rmdir
#define rename dx_w_rename
#define unlink dx_w_unlink
#define chdir dx_w_chdir
#define getcwd dx_w_getcwd
#define getenv dx_w_getenv
#define strerror dx_w_strerror
#define clock_gettime dx_w_clock_gettime
#define abort dx_w_abort
#define off_t int64_t
#define mode_t int
#define uid_t unsigned
#define gid_t unsigned
#define lseek dx_w_lseek
#define pread dx_w_pread
#define pwrite dx_w_pwrite
#define ftruncate dx_w_ftruncate
#define fsync dx_w_fsync
#define fdatasync dx_w_fsync
#define flock dx_w_flock
#define futimens dx_w_futimens
#define isatty dx_w_isatty
#define mkstemp dx_w_mkstemp
#define chown dx_w_chown
#define lchown dx_w_chown
#define fchown dx_w_fchown
#define mkfifo dx_w_mkfifo
/* A directory being read always says what each entry is (d_type), so
 * nothing asks about one through the directory's descriptor: there is
 * none to have. */
#define dirfd(d) ((void)(d), -1)
#define fstatat(fd, name, st, flags) ((void)(fd), (void)(name), (void)(st), (void)(flags), errno = ENOSYS, -1)
#define socket dx_w_socket
#define bind dx_w_bind
#define listen dx_w_listen
#define accept dx_w_accept
#define connect dx_w_connect
#define getsockopt dx_w_getsockopt
#define setsockopt dx_w_setsockopt
#define getsockname dx_w_getsockname
#define shutdown dx_w_shutdown
#ifndef SHUT_WR
#define SHUT_WR 1 /* SD_SEND */
#endif
#define getpeername dx_w_getpeername
#define sendto dx_w_sendto
#define recvfrom dx_w_recvfrom

#endif
