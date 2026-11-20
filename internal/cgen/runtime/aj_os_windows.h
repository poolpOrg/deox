/* aljunalang runtime: Windows, first half (aj_os.h includes it).
 *
 * aj.c is written against POSIX, and on Windows it stays so: this file
 * gives it the POSIX calls it makes, over Win32. A descriptor is a
 * number in a table of the runtime's own (aj_os_windows.c), which
 * holds a file handle, a pipe, a console or a socket; read, write and
 * close go by what the number holds, paths are UTF-8 and become
 * UTF-16, and every failure is reported in errno with the code POSIX
 * gives it. The names are rebound with macros, here and only here, so
 * that the text of aj.c does not have to say which system it is on.
 *
 * Built with mingw-w64 (gcc or clang); the threads are winpthreads',
 * which every mingw-w64 distribution carries. */
#ifndef AJ_OS_WINDOWS_H
#define AJ_OS_WINDOWS_H

#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <sched.h>

/* ------------------------------------------------------------------ */
/* The processor                                                       */

#define AJ_SYM(x) #x

#if !defined(__x86_64__)
#error "aljunalang runtime: on Windows only x86-64 is supported (the context switch for arm64 is not written)"
#endif

/* What a task that is not running keeps: the registers the Windows x64
 * convention says a call preserves (which include rdi, rsi and xmm6 to
 * xmm15), the stack pointer, and the three words of the thread's
 * information block that say where the current stack is. Windows
 * reads those when it looks for exception handlers and when it grows
 * a thread's stack, so they go wherever the stack pointer goes. */
typedef struct aj_ctx {
	uint64_t rbx, rbp, rdi, rsi, r12, r13, r14, r15; /* 0..56 */
	uint64_t rsp;                                    /* 64    */
	uint64_t stack_base;                             /* 72: gs:[0x08], the highest address */
	uint64_t stack_limit;                            /* 80: gs:[0x10], the lowest committed */
	uint64_t stack_dealloc;                          /* 88: gs:[0x1478], the lowest reserved */
	uint8_t xmm[160];                                /* 96: xmm6..xmm15 */
} aj_ctx;

#define AJ_CTX_SP(c) ((uintptr_t)(c)->rsp)

static inline void aj_ctx_init(aj_ctx *c, void *stack, size_t size, uintptr_t top, void (*entry)(void)) {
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
/* What the runtime's optional hooks are here (aj_os.h)                */

#define AJ_OS_RANDOM 1
#define AJ_OS_BACKTRACE 1
#define AJ_OS_DLADDR 1
#define AJ_OS_NO_PROFILER 1
#define AJ_OS_NO_VALGRIND 1
#define AJ_OS_POLL_REARM 1

static void aj_os_random(unsigned char *buf, size_t n);
static int aj_os_backtrace(void **pcs, int max);

/* The DWARF line table of the program, for aj.c's reader of it. */
#define AJ_OS_BT_LINES 1
typedef struct aj_bt_image {
	const uint8_t *line, *line_str, *debug_str;
	size_t linesz, line_strsz, debug_strsz;
} aj_bt_image;
static bool aj_os_bt_image(aj_bt_image *im, uintptr_t *bias);

typedef struct aj_w_dl_info {
	const char *dli_sname;
	void *dli_saddr;
} aj_w_dl_info;
static int aj_w_dladdr(const void *addr, aj_w_dl_info *info);
#define Dl_info aj_w_dl_info
#define dladdr aj_w_dladdr

/* ------------------------------------------------------------------ */
/* POSIX, as far as aj.c uses it                                       */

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
typedef struct aj_w_stat {
	int64_t st_size;
	unsigned st_mode;
	unsigned st_nlink;
	int st_uid, st_gid;
	uint64_t st_ino, st_dev;
	int64_t st_blocks;
	int st_blksize;
	struct timespec st_mtim, st_atim, st_ctim;
} aj_w_stat_t;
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

typedef struct aj_w_dirent {
	unsigned char d_type;
	char d_name[MAX_PATH * 4 + 4]; /* UTF-8 */
} aj_w_dirent;
typedef struct aj_w_dir aj_w_dir;

static int aj_w_open(const char *path, int flags, ...);
static int aj_w_close(int fd);
static ssize_t aj_w_read(int fd, void *p, size_t n);
static ssize_t aj_w_write(int fd, const void *p, size_t n);
static int aj_w_dup(int fd);
static int aj_w_fcntl(int fd, int cmd, ...);
static int aj_w_fstat(int fd, aj_w_stat_t *st);
static int aj_w_stat(const char *path, aj_w_stat_t *st);
static int aj_w_lstat(const char *path, aj_w_stat_t *st);
static aj_w_dir *aj_w_opendir(const char *path);
static aj_w_dirent *aj_w_readdir(aj_w_dir *d);
static int aj_w_closedir(aj_w_dir *d);
static int aj_w_mkdir(const char *path, int mode);
static int aj_w_chmod(const char *path, int mode);
static int aj_w_utimensat(int dirfd, const char *path, const struct timespec ts[2], int flags);
static int aj_w_symlink(const char *target, const char *link);
static ssize_t aj_w_readlink(const char *path, char *buf, size_t cap);
static int aj_w_link(const char *from, const char *to);
static int aj_w_truncate(const char *path, int64_t size);
static int aj_w_rmdir(const char *path);
static int aj_w_rename(const char *from, const char *to);
static int aj_w_unlink(const char *path);
static int aj_w_chdir(const char *path);
static char *aj_w_getcwd(char *buf, size_t cap);
static char *aj_w_getenv(const char *name);
static const char *aj_w_strerror(int code);
static int aj_w_clock_gettime(int clock, struct timespec *ts);
/* The end of a panic. The C runtime's abort may add words of its own
 * after the panic's and may ask Windows to report a crash; this ends
 * the process with abort's exit status, 3, and nothing else. */
__attribute__((noreturn)) static void aj_w_abort(void);

/* Calls on open files that aj.c makes or may come to make. One that is
 * not used yet is no fault. */
#define AJ_W_SPARE __attribute__((unused))
AJ_W_SPARE static int64_t aj_w_lseek(int fd, int64_t off, int whence);
AJ_W_SPARE static ssize_t aj_w_pread(int fd, void *p, size_t n, int64_t off);
AJ_W_SPARE static ssize_t aj_w_pwrite(int fd, const void *p, size_t n, int64_t off);
AJ_W_SPARE static int aj_w_ftruncate(int fd, int64_t size);
AJ_W_SPARE static int aj_w_fsync(int fd);
AJ_W_SPARE static int aj_w_flock(int fd, int op);
AJ_W_SPARE static int aj_w_futimens(int fd, const struct timespec ts[2]);
AJ_W_SPARE static int aj_w_isatty(int fd);
AJ_W_SPARE static int aj_w_mkstemp(char *name);
/* Windows has no owners of files to change and no named pipes in the
 * file system: ENOSYS. */
AJ_W_SPARE static int aj_w_chown(const char *path, unsigned uid, unsigned gid);
AJ_W_SPARE static int aj_w_fchown(int fd, unsigned uid, unsigned gid);
AJ_W_SPARE static int aj_w_mkfifo(const char *path, int mode);

static int aj_w_socket(int family, int type, int proto);
static int aj_w_bind(int fd, const struct sockaddr *sa, socklen_t len);
static int aj_w_listen(int fd, int backlog);
static int aj_w_accept(int fd, struct sockaddr *sa, socklen_t *len);
static int aj_w_connect(int fd, const struct sockaddr *sa, socklen_t len);
static int aj_w_getsockopt(int fd, int level, int name, void *val, socklen_t *len);
static int aj_w_setsockopt(int fd, int level, int name, const void *val, socklen_t len);
static int aj_w_getsockname(int fd, struct sockaddr *sa, socklen_t *len);
static int aj_w_shutdown(int fd, int how);
static int aj_w_getpeername(int fd, struct sockaddr *sa, socklen_t *len);
static ssize_t aj_w_sendto(int fd, const void *p, size_t n, int flags, const struct sockaddr *sa, socklen_t len);
static ssize_t aj_w_recvfrom(int fd, void *p, size_t n, int flags, struct sockaddr *sa, socklen_t *len);

/* There are no signals to keep from a thread. */
typedef int aj_w_sigset_t;
#define sigset_t aj_w_sigset_t
#define sigfillset(set) ((void)(*(set) = 0))
static inline int aj_w_sigmask(int how, const aj_w_sigset_t *set, aj_w_sigset_t *old) {
	(void)how;
	(void)set;
	if (old != NULL) *old = 0;
	return 0;
}
#undef pthread_sigmask
#define pthread_sigmask aj_w_sigmask
#ifndef SIG_BLOCK
#define SIG_BLOCK 0
#endif
#ifndef SIG_SETMASK
#define SIG_SETMASK 2
#endif

/* aj_os_windows.c takes every one of these back before it calls the
 * system: keep the two lists the same. */
#define open aj_w_open
#define close aj_w_close
#define read aj_w_read
#define write aj_w_write
#define dup aj_w_dup
#define fcntl aj_w_fcntl
#define fstat aj_w_fstat
#define stat aj_w_stat
#define lstat aj_w_lstat
#define DIR aj_w_dir
#define dirent aj_w_dirent
#define opendir aj_w_opendir
#define readdir aj_w_readdir
#define closedir aj_w_closedir
#define mkdir aj_w_mkdir
#define chmod aj_w_chmod
#define utimensat aj_w_utimensat
#define symlink aj_w_symlink
#define readlink aj_w_readlink
#define link aj_w_link
#define truncate aj_w_truncate
#define rmdir aj_w_rmdir
#define rename aj_w_rename
#define unlink aj_w_unlink
#define chdir aj_w_chdir
#define getcwd aj_w_getcwd
#define getenv aj_w_getenv
#define strerror aj_w_strerror
#define clock_gettime aj_w_clock_gettime
#define abort aj_w_abort
#define off_t int64_t
#define mode_t int
#define uid_t unsigned
#define gid_t unsigned
#define lseek aj_w_lseek
#define pread aj_w_pread
#define pwrite aj_w_pwrite
#define ftruncate aj_w_ftruncate
#define fsync aj_w_fsync
#define fdatasync aj_w_fsync
#define flock aj_w_flock
#define futimens aj_w_futimens
#define isatty aj_w_isatty
#define mkstemp aj_w_mkstemp
#define chown aj_w_chown
#define lchown aj_w_chown
#define fchown aj_w_fchown
#define mkfifo aj_w_mkfifo
/* A directory being read always says what each entry is (d_type), so
 * nothing asks about one through the directory's descriptor: there is
 * none to have. */
#define dirfd(d) ((void)(d), -1)
#define fstatat(fd, name, st, flags) ((void)(fd), (void)(name), (void)(st), (void)(flags), errno = ENOSYS, -1)
#define socket aj_w_socket
#define bind aj_w_bind
#define listen aj_w_listen
#define accept aj_w_accept
#define connect aj_w_connect
#define getsockopt aj_w_getsockopt
#define setsockopt aj_w_setsockopt
#define getsockname aj_w_getsockname
#define shutdown aj_w_shutdown
#ifndef SHUT_WR
#define SHUT_WR 1 /* SD_SEND */
#endif
#define getpeername aj_w_getpeername
#define sendto aj_w_sendto
#define recvfrom aj_w_recvfrom

#endif
