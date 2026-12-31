/* deox runtime: the system's half for Windows (deox_os.h,
 * deox_os_windows.h). Included by deox.c; not a unit of its own.
 *
 * What is here: the table of descriptors and the POSIX calls deox.c
 * makes on them; paths in UTF-8 over the UTF-16 calls; sockets with
 * errno; a poller that asks select; the context switch for the Windows
 * x64 convention; process spawning, with the quoting of the command
 * line; console control events as signals.
 *
 * What is not: the profiler and the task dump (there is no SIGPROF to
 * sample with; a sampling thread is the way and is not written), and
 * file and line in a panic's trace (the frames are named from the
 * executable's symbol table; the line tables are not read yet). */

/* From here on the POSIX names are the system's again (the list is
 * deox_os_windows.h's). */
#undef open
#undef close
#undef read
#undef write
#undef dup
#undef fcntl
#undef fstat
#undef stat
#undef lstat
#undef DIR
#undef dirent
#undef opendir
#undef readdir
#undef closedir
#undef mkdir
#undef chmod
#undef utimensat
#undef symlink
#undef readlink
#undef link
#undef truncate
#undef rmdir
#undef rename
#undef unlink
#undef chdir
#undef getcwd
#undef getenv
#undef strerror
#undef clock_gettime
#undef abort
#undef off_t
#undef mode_t
#undef uid_t
#undef gid_t
#undef lseek
#undef pread
#undef pwrite
#undef ftruncate
#undef fsync
#undef fdatasync
#undef flock
#undef futimens
#undef isatty
#undef mkstemp
#undef chown
#undef lchown
#undef fchown
#undef mkfifo
#undef dirfd
#undef fstatat
#undef socket
#undef bind
#undef listen
#undef accept
#undef connect
#undef getsockopt
#undef setsockopt
#undef getsockname
#undef shutdown
#undef getpeername
#undef sendto
#undef recvfrom

#include <bcrypt.h>
#include <io.h>
#include <winioctl.h>

#define DX_WT_ALLOC(n) malloc(n)
#define DX_WT_FREE(p) free(p)
#include "deox_os_wintext.h"

/* ------------------------------------------------------------------ */
/* Errors                                                              */

/* The errno POSIX gives the failure a Win32 call reports. */
static int dx_w_errno(DWORD e) {
	switch (e) {
	case ERROR_SUCCESS: return 0;
	case ERROR_FILE_NOT_FOUND:
	case ERROR_PATH_NOT_FOUND:
	case ERROR_INVALID_DRIVE:
	case ERROR_BAD_NETPATH:
	case ERROR_BAD_NET_NAME:
	case ERROR_BAD_PATHNAME:
	case ERROR_MOD_NOT_FOUND:
	case ERROR_PROC_NOT_FOUND: return ENOENT;
	case ERROR_ACCESS_DENIED:
	case ERROR_SHARING_VIOLATION:
	case ERROR_LOCK_VIOLATION:
	case ERROR_CANNOT_MAKE:
	case ERROR_WRITE_PROTECT:
	case ERROR_CURRENT_DIRECTORY: return EACCES;
	case ERROR_PRIVILEGE_NOT_HELD: return EPERM;
	case ERROR_FILE_EXISTS:
	case ERROR_ALREADY_EXISTS: return EEXIST;
	case ERROR_DIR_NOT_EMPTY: return ENOTEMPTY;
	case ERROR_DIRECTORY: return ENOTDIR;
	case ERROR_NOT_ENOUGH_MEMORY:
	case ERROR_OUTOFMEMORY:
	case ERROR_COMMITMENT_LIMIT: return ENOMEM;
	case ERROR_TOO_MANY_OPEN_FILES: return EMFILE;
	case ERROR_INVALID_HANDLE: return EBADF;
	case ERROR_BROKEN_PIPE:
	case ERROR_NO_DATA:
	case ERROR_PIPE_NOT_CONNECTED: return EPIPE;
	case ERROR_DISK_FULL:
	case ERROR_HANDLE_DISK_FULL: return ENOSPC;
	case ERROR_NOT_SAME_DEVICE: return EXDEV;
	case ERROR_INVALID_PARAMETER:
	case ERROR_INVALID_NAME:
	case ERROR_INVALID_FUNCTION:
	case ERROR_NOT_A_REPARSE_POINT:
	case ERROR_NEGATIVE_SEEK: return EINVAL;
	case ERROR_FILENAME_EXCED_RANGE: return ENAMETOOLONG;
	case ERROR_BUSY:
	case ERROR_PIPE_BUSY: return EBUSY;
	case ERROR_NOT_SUPPORTED:
	case ERROR_CALL_NOT_IMPLEMENTED: return ENOSYS;
	case ERROR_OPERATION_ABORTED: return ECANCELED;
	case ERROR_BAD_EXE_FORMAT:
	case ERROR_EXE_MACHINE_TYPE_MISMATCH: return ENOEXEC;
	case ERROR_CANT_RESOLVE_FILENAME: return ELOOP;
	case ERROR_WAIT_NO_CHILDREN: return ECHILD;
	}
	return EIO;
}

/* The errno of a Winsock failure. */
static int dx_w_sockerr(int e) {
	switch (e) {
	case 0: return 0;
	case WSAEWOULDBLOCK: return EAGAIN;
	case WSAEINTR: return EINTR;
	case WSAEBADF: return EBADF;
	case WSAENOTSOCK: return ENOTSOCK;
	case WSAEACCES: return EACCES;
	case WSAEFAULT: return EFAULT;
	case WSAEINVAL: return EINVAL;
	case WSAEMFILE: return EMFILE;
	case WSAEINPROGRESS: return EINPROGRESS;
	case WSAEALREADY: return EALREADY;
	case WSAEDESTADDRREQ: return EDESTADDRREQ;
	case WSAEMSGSIZE: return EMSGSIZE;
	case WSAEPROTOTYPE: return EPROTOTYPE;
	case WSAENOPROTOOPT: return ENOPROTOOPT;
	case WSAEPROTONOSUPPORT: return EPROTONOSUPPORT;
	case WSAEOPNOTSUPP: return EOPNOTSUPP;
	case WSAEAFNOSUPPORT: return EAFNOSUPPORT;
	case WSAEADDRINUSE: return EADDRINUSE;
	case WSAEADDRNOTAVAIL: return EADDRNOTAVAIL;
	case WSAENETDOWN: return ENETDOWN;
	case WSAENETUNREACH: return ENETUNREACH;
	case WSAENETRESET: return ENETRESET;
	case WSAECONNABORTED: return ECONNABORTED;
	case WSAECONNRESET:
	case WSAEDISCON: return ECONNRESET;
	case WSAENOBUFS: return ENOBUFS;
	case WSAEISCONN: return EISCONN;
	case WSAENOTCONN: return ENOTCONN;
	case WSAESHUTDOWN: return EPIPE;
	case WSAETIMEDOUT: return ETIMEDOUT;
	case WSAECONNREFUSED: return ECONNREFUSED;
	case WSAEHOSTUNREACH: return EHOSTUNREACH;
	case WSAENAMETOOLONG: return ENAMETOOLONG;
	case WSA_NOT_ENOUGH_MEMORY: return ENOMEM;
	}
	return EIO;
}

/* The C runtime has words for the errors of files and not always for
 * those of sockets, which it never returns itself; these are Linux's. */
static const char *dx_w_strerror(int code) {
	switch (code) {
	case EADDRINUSE: return "Address already in use";
	case EADDRNOTAVAIL: return "Cannot assign requested address";
	case EAFNOSUPPORT: return "Address family not supported by protocol";
	case EALREADY: return "Operation already in progress";
	case ECANCELED: return "Operation canceled";
	case ECONNABORTED: return "Software caused connection abort";
	case ECONNREFUSED: return "Connection refused";
	case ECONNRESET: return "Connection reset by peer";
	case EDESTADDRREQ: return "Destination address required";
	case EHOSTUNREACH: return "No route to host";
	case EINPROGRESS: return "Operation now in progress";
	case EISCONN: return "Transport endpoint is already connected";
	case ELOOP: return "Too many levels of symbolic links";
	case EMSGSIZE: return "Message too long";
	case ENETDOWN: return "Network is down";
	case ENETRESET: return "Network dropped connection on reset";
	case ENETUNREACH: return "Network is unreachable";
	case ENOBUFS: return "No buffer space available";
	case ENOPROTOOPT: return "Protocol not available";
	case ENOTCONN: return "Transport endpoint is not connected";
	case ENOTSOCK: return "Socket operation on non-socket";
	case ENOTSUP: return "Operation not supported";
	case EOPNOTSUPP: return "Operation not supported";
	case EOVERFLOW: return "Value too large for defined data type";
	case EPROTO: return "Protocol error";
	case EPROTONOSUPPORT: return "Protocol not supported";
	case EPROTOTYPE: return "Protocol wrong type for socket";
	case ETIMEDOUT: return "Connection timed out";
	case EWOULDBLOCK: return "Resource temporarily unavailable";
	}
	return strerror(code);
}

const char *dx_rt_strerror(int code) { return dx_w_strerror(code); }

/* The errno of a failed read or write on a connection. Windows says
 * "connection aborted" where the connection was reset and this side's
 * own stack was the one to notice (data was still unsent, or unread,
 * when the peer went away); POSIX keeps that word for accept and
 * calls this a reset, and so do the programs that tell the two apart. */
static int dx_w_stream_err(int e) {
	return e == WSAECONNABORTED ? ECONNRESET : dx_w_sockerr(e);
}

/* ------------------------------------------------------------------ */
/* Text and paths                                                      */

/* UTF-8 to a zero-terminated UTF-16 string, or NULL with errno set. */
static wchar_t *dx_w_wide(const char *s, size_t n) {
	_Static_assert(sizeof(wchar_t) == sizeof(uint16_t), "wchar_t is a UTF-16 unit on Windows");
	if (memchr(s, 0, n) != NULL) {
		errno = EINVAL;
		return NULL;
	}
	wchar_t *w = (wchar_t *)dx_wt_to_utf16(s, n, NULL);
	if (w == NULL) errno = ENOMEM;
	return w;
}

static char *dx_w_utf8(const wchar_t *w, size_t n, size_t *len) {
	char *s = dx_wt_to_utf8((const uint16_t *)w, n, len);
	if (s == NULL) errno = ENOMEM;
	return s;
}

/* A path as the Win32 calls want it. Either separator is taken. A path
 * of 248 units or more is made absolute and given the \\?\ prefix,
 * past which Windows does no parsing and has no limit of 260. */
static wchar_t *dx_w_path(const char *path) {
	wchar_t *w = dx_w_wide(path, strlen(path));
	if (w == NULL) return NULL;
	size_t n = wcslen(w);
	if (n < 248 || wcsncmp(w, L"\\\\?\\", 4) == 0) return w;
	DWORD need = GetFullPathNameW(w, 0, NULL, NULL);
	if (need == 0 || need > 32767) {
		free(w);
		errno = ENAMETOOLONG;
		return NULL;
	}
	wchar_t *full = malloc(((size_t)need + 8) * sizeof(wchar_t));
	if (full == NULL) {
		free(w);
		errno = ENOMEM;
		return NULL;
	}
	/* \\server\share\x becomes \\?\UNC\server\share\x. */
	wchar_t *abs = full + 8;
	DWORD got = GetFullPathNameW(w, need, abs, NULL);
	free(w);
	if (got == 0 || got >= need) {
		free(full);
		errno = ENAMETOOLONG;
		return NULL;
	}
	wchar_t *out;
	if (abs[0] == L'\\' && abs[1] == L'\\') {
		out = abs - 6;
		memcpy(out, L"\\\\?\\UNC", 7 * sizeof(wchar_t));
	} else {
		out = abs - 4;
		memcpy(out, L"\\\\?\\", 4 * sizeof(wchar_t));
	}
	memmove(full, out, (wcslen(out) + 1) * sizeof(wchar_t));
	return full;
}

/* Nanoseconds since 1970 of a FILETIME, which counts hundreds of them
 * since 1601. */
static int64_t dx_w_filetime_ns(FILETIME ft) {
	int64_t t = (int64_t)((uint64_t)ft.dwHighDateTime << 32 | ft.dwLowDateTime);
	return (t - 116444736000000000LL) * 100;
}

static FILETIME dx_w_ns_filetime(int64_t ns) {
	int64_t t = ns / 100 + 116444736000000000LL;
	FILETIME ft;
	ft.dwLowDateTime = (DWORD)(uint64_t)t;
	ft.dwHighDateTime = (DWORD)((uint64_t)t >> 32);
	return ft;
}

/* ------------------------------------------------------------------ */
/* Descriptors                                                         */

enum { DX_W_FREE, DX_W_FILE, DX_W_PIPE, DX_W_CONSOLE, DX_W_SOCKET, DX_W_NUL };

typedef struct dx_w_fd {
	int kind;
	HANDLE h; /* a file, a pipe or a console */
	SOCKET s;
	bool nonblock;
	int lock; /* the flock this descriptor holds: 0, LOCK_SH or LOCK_EX */
	/* A console is written whole characters: the bytes of one that a
	 * write ended in the middle of wait here for the rest. */
	unsigned char tail[4];
	int ntail;
} dx_w_fd;

static struct {
	pthread_mutex_t mu;
	dx_w_fd *v;
	int n;
} dx_w_fds = { .mu = PTHREAD_MUTEX_INITIALIZER };

/* What an open handle is. */
static int dx_w_handle_kind(HANDLE h) {
	if (h == NULL || h == INVALID_HANDLE_VALUE) return DX_W_NUL;
	DWORD mode;
	switch (GetFileType(h)) {
	case FILE_TYPE_CHAR: return GetConsoleMode(h, &mode) ? DX_W_CONSOLE : DX_W_FILE;
	case FILE_TYPE_PIPE: return DX_W_PIPE;
	}
	return DX_W_FILE;
}

/* The lowest free number, holding e; -1 with errno set. */
static int dx_w_fd_new(dx_w_fd e) {
	pthread_mutex_lock(&dx_w_fds.mu);
	int fd = 0;
	while (fd < dx_w_fds.n && dx_w_fds.v[fd].kind != DX_W_FREE) fd++;
	if (fd == dx_w_fds.n) {
		int n = dx_w_fds.n ? dx_w_fds.n * 2 : 64;
		dx_w_fd *v = realloc(dx_w_fds.v, (size_t)n * sizeof *v);
		if (v == NULL) {
			pthread_mutex_unlock(&dx_w_fds.mu);
			errno = ENOMEM;
			return -1;
		}
		memset(v + dx_w_fds.n, 0, (size_t)(n - dx_w_fds.n) * sizeof *v);
		dx_w_fds.v = v;
		dx_w_fds.n = n;
	}
	dx_w_fds.v[fd] = e;
	pthread_mutex_unlock(&dx_w_fds.mu);
	return fd;
}

static int dx_w_fd_handle(HANDLE h, int kind) {
	dx_w_fd e;
	memset(&e, 0, sizeof e);
	e.kind = kind;
	e.h = h;
	e.s = INVALID_SOCKET;
	return dx_w_fd_new(e);
}

/* A copy of what fd holds; false with EBADF. */
static bool dx_w_fd_get(int fd, dx_w_fd *out) {
	bool ok = false;
	pthread_mutex_lock(&dx_w_fds.mu);
	if (fd >= 0 && fd < dx_w_fds.n && dx_w_fds.v[fd].kind != DX_W_FREE) {
		*out = dx_w_fds.v[fd];
		ok = true;
	}
	pthread_mutex_unlock(&dx_w_fds.mu);
	if (!ok) errno = EBADF;
	return ok;
}

static void dx_w_poll_forget(int fd);

static int dx_w_close(int fd) {
	dx_w_fd e;
	pthread_mutex_lock(&dx_w_fds.mu);
	bool ok = fd >= 0 && fd < dx_w_fds.n && dx_w_fds.v[fd].kind != DX_W_FREE;
	if (ok) {
		e = dx_w_fds.v[fd];
		memset(&dx_w_fds.v[fd], 0, sizeof e);
	}
	pthread_mutex_unlock(&dx_w_fds.mu);
	if (!ok) {
		errno = EBADF;
		return -1;
	}
	dx_w_poll_forget(fd);
	if (e.kind == DX_W_SOCKET) closesocket(e.s);
	else if (e.kind != DX_W_NUL) CloseHandle(e.h);
	return 0;
}

static int dx_w_dup(int fd) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	if (e.kind == DX_W_NUL) return dx_w_fd_new(e);
	HANDLE src = e.kind == DX_W_SOCKET ? (HANDLE)e.s : e.h, dst;
	HANDLE self = GetCurrentProcess();
	if (!DuplicateHandle(self, src, self, &dst, 0, FALSE, DUPLICATE_SAME_ACCESS)) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	if (e.kind == DX_W_SOCKET) e.s = (SOCKET)dst; else e.h = dst;
	e.ntail = 0;
	int r = dx_w_fd_new(e);
	if (r < 0) CloseHandle(dst);
	return r;
}

/* Only the non-blocking flag means anything: a socket has one, and a
 * pipe has PIPE_NOWAIT, with which a read of an empty pipe and a write
 * to a full one return at once. A pipe that will not take the mode (it
 * was opened without the right to) stays as it is, and a read from it
 * holds its worker, as a read from a console does. */
static int dx_w_fcntl(int fd, int cmd, ...) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	if (cmd == F_GETFL) return e.nonblock ? O_NONBLOCK : 0;
	if (cmd != F_SETFL) return 0;
	va_list ap;
	va_start(ap, cmd);
	int flags = va_arg(ap, int);
	va_end(ap);
	bool on = (flags & O_NONBLOCK) != 0;
	if (e.kind == DX_W_SOCKET) {
		u_long v = on ? 1 : 0;
		if (ioctlsocket(e.s, FIONBIO, &v) != 0) {
			errno = dx_w_sockerr(WSAGetLastError());
			return -1;
		}
	} else if (e.kind == DX_W_PIPE) {
		DWORD mode = PIPE_READMODE_BYTE | (on ? PIPE_NOWAIT : PIPE_WAIT);
		if (!SetNamedPipeHandleState(e.h, &mode, NULL, NULL)) return 0;
	} else {
		return 0;
	}
	pthread_mutex_lock(&dx_w_fds.mu);
	if (fd < dx_w_fds.n && dx_w_fds.v[fd].kind == e.kind) dx_w_fds.v[fd].nonblock = on;
	pthread_mutex_unlock(&dx_w_fds.mu);
	return 0;
}

/* A line typed at the console, as UTF-8. Ctrl-Z at the start of a line
 * is the end of input, as it is for every console program. */
static ssize_t dx_w_console_read(HANDLE h, char *p, size_t n) {
	wchar_t w[256];
	/* A UTF-16 unit is at most three bytes of UTF-8. */
	DWORD want = (DWORD)(n / 3 < 256 ? n / 3 : 256), got = 0;
	if (want == 0) {
		/* Too small a buffer to be sure a character fits: bytes as they are. */
		if (!ReadFile(h, p, (DWORD)n, &got, NULL)) {
			errno = dx_w_errno(GetLastError());
			return -1;
		}
		return (ssize_t)got;
	}
	if (!ReadConsoleW(h, w, want, &got, NULL)) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	if (got > 0 && w[0] == 0x1a) return 0;
	size_t len;
	char *s = dx_w_utf8(w, got, &len);
	if (s == NULL) return -1;
	if (len > n) len = n;
	memcpy(p, s, len);
	free(s);
	return (ssize_t)len;
}

static ssize_t dx_w_read(int fd, void *p, size_t n) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	if (n > 0x40000000) n = 0x40000000;
	if (e.kind == DX_W_SOCKET) {
		int r = recv(e.s, p, (int)n, 0);
		if (r == SOCKET_ERROR) {
			errno = dx_w_stream_err(WSAGetLastError());
			return -1;
		}
		return r;
	}
	if (e.kind == DX_W_NUL) return 0;
	if (e.kind == DX_W_CONSOLE) return dx_w_console_read(e.h, p, n);
	for (;;) {
		DWORD got = 0;
		if (ReadFile(e.h, p, (DWORD)n, &got, NULL)) {
			/* A pipe hands over a write of no bytes as a read of none,
			 * which is not its end. */
			if (got == 0 && n > 0 && e.kind == DX_W_PIPE) {
				if (!e.nonblock) continue;
				errno = EAGAIN;
				return -1;
			}
			return (ssize_t)got;
		}
		DWORD err = GetLastError();
		if (err == ERROR_BROKEN_PIPE || err == ERROR_HANDLE_EOF || err == ERROR_PIPE_NOT_CONNECTED) return 0;
		if (err == ERROR_NO_DATA && e.kind == DX_W_PIPE) {
			errno = EAGAIN;
			return -1;
		}
		/* A directory opens, as it does on POSIX, and does not read. */
		errno = err == ERROR_INVALID_FUNCTION ? EISDIR : dx_w_errno(err);
		return -1;
	}
}

/* Text for the console goes there as UTF-16, whatever code page the
 * console is set to. The bytes of a character cut by the end of the
 * write are kept for the next one. */
static ssize_t dx_w_console_write(int fd, dx_w_fd *e, const char *p, size_t n) {
	size_t total = (size_t)e->ntail + n;
	char *all = malloc(total + 1);
	if (all == NULL) {
		errno = ENOMEM;
		return -1;
	}
	memcpy(all, e->tail, (size_t)e->ntail);
	memcpy(all + e->ntail, p, n);
	size_t keep = dx_wt_utf8_tail(all, total);
	size_t wlen;
	uint16_t *w = dx_wt_to_utf16(all, total - keep, &wlen);
	if (w == NULL) {
		free(all);
		errno = ENOMEM;
		return -1;
	}
	size_t done = 0;
	while (done < wlen) {
		DWORD chunk = (DWORD)(wlen - done < 8192 ? wlen - done : 8192), wrote = 0;
		if (!WriteConsoleW(e->h, w + done, chunk, &wrote, NULL) || wrote == 0) {
			DWORD err = GetLastError();
			free(w);
			free(all);
			errno = dx_w_errno(err);
			return -1;
		}
		done += wrote;
	}
	pthread_mutex_lock(&dx_w_fds.mu);
	if (fd < dx_w_fds.n && dx_w_fds.v[fd].kind == DX_W_CONSOLE) {
		memcpy(dx_w_fds.v[fd].tail, all + total - keep, keep);
		dx_w_fds.v[fd].ntail = (int)keep;
	}
	pthread_mutex_unlock(&dx_w_fds.mu);
	free(w);
	free(all);
	return (ssize_t)n;
}

static ssize_t dx_w_write(int fd, const void *p, size_t n) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	if (n > 0x40000000) n = 0x40000000;
	if (e.kind == DX_W_SOCKET) {
		/* Winsock takes a send of any size whole while its buffer is not
		 * yet full, however small the buffer: one call could put all of
		 * a program's memory in the kernel, and a peer that reads
		 * nothing would never make the writer wait. Offered a buffer's
		 * worth at a time, the socket says it would block once that
		 * much is waiting, as a POSIX socket does. */
		if (n > 65536) n = 65536;
		int r = send(e.s, p, (int)n, 0);
		if (r == SOCKET_ERROR) {
			errno = dx_w_stream_err(WSAGetLastError());
			return -1;
		}
		return r;
	}
	if (e.kind == DX_W_NUL) return (ssize_t)n;
	if (e.kind == DX_W_CONSOLE) return dx_w_console_write(fd, &e, p, n);
	/* A non-blocking pipe takes a write whole or not at all, so it is
	 * offered no more than the pipe is sure to hold when empty. */
	if (e.kind == DX_W_PIPE && e.nonblock && n > 4096) n = 4096;
	DWORD wrote = 0;
	if (!WriteFile(e.h, p, (DWORD)n, &wrote, NULL)) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	if (wrote == 0 && n > 0 && e.kind == DX_W_PIPE && e.nonblock) {
		errno = EAGAIN;
		return -1;
	}
	return (ssize_t)wrote;
}

/* ------------------------------------------------------------------ */
/* Files                                                               */

#define DX_W_TAG_MOUNT_POINT 0xA0000003u
#define DX_W_TAG_SYMLINK 0xA000000Cu

static int dx_w_stat_handle(HANDLE h, dx_w_stat_t *st);

/* Files are opened so that another handle may read, write, rename and
 * delete them meanwhile, as on POSIX; a directory opens too. */
static int dx_w_open(const char *path, int flags, ...) {
	int mode = 0666;
	if (flags & O_CREAT) {
		va_list ap;
		va_start(ap, flags);
		mode = va_arg(ap, int);
		va_end(ap);
	}
	wchar_t *w = dx_w_path(path);
	if (w == NULL) return -1;
	DWORD access = GENERIC_READ;
	switch (flags & (O_RDONLY | O_WRONLY | O_RDWR)) {
	case O_WRONLY: access = GENERIC_WRITE; break;
	case O_RDWR: access = GENERIC_READ | GENERIC_WRITE; break;
	}
	/* The system then puts every write at the end, atomically. */
	if (flags & O_APPEND) access = (access & ~(DWORD)GENERIC_WRITE) | FILE_APPEND_DATA | FILE_WRITE_ATTRIBUTES | SYNCHRONIZE;
	DWORD how = OPEN_EXISTING;
	if ((flags & (O_CREAT | O_EXCL)) == (O_CREAT | O_EXCL)) how = CREATE_NEW;
	else if ((flags & (O_CREAT | O_TRUNC)) == (O_CREAT | O_TRUNC)) how = CREATE_ALWAYS;
	else if (flags & O_CREAT) how = OPEN_ALWAYS;
	else if (flags & O_TRUNC) how = TRUNCATE_EXISTING;
	DWORD attrs = FILE_FLAG_BACKUP_SEMANTICS | ((flags & O_CREAT) && !(mode & 0200) ? FILE_ATTRIBUTE_READONLY : FILE_ATTRIBUTE_NORMAL);
	if (flags & O_SYNC) attrs |= FILE_FLAG_WRITE_THROUGH;
	/* O_EXCL makes the file or fails, and a link at the name is
	 * something there, whether or not it leads anywhere: Windows would
	 * follow it and make the file it names. */
	if (how == CREATE_NEW) attrs |= FILE_FLAG_OPEN_REPARSE_POINT;
	/* The link itself is opened, to be looked at and refused below. */
	if (flags & O_NOFOLLOW) attrs |= FILE_FLAG_OPEN_REPARSE_POINT;
	DWORD share = FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE;
	HANDLE h = CreateFileW(w, access, share, NULL, how, attrs, NULL);
	if (h == INVALID_HANDLE_VALUE && how == CREATE_ALWAYS && GetLastError() == ERROR_ACCESS_DENIED) {
		/* A hidden or system file is not created over, and is truncated. */
		h = CreateFileW(w, access, share, NULL, TRUNCATE_EXISTING, FILE_FLAG_BACKUP_SEMANTICS, NULL);
		if (h == INVALID_HANDLE_VALUE) SetLastError(ERROR_ACCESS_DENIED);
	}
	DWORD err = GetLastError();
	free(w);
	if (h == INVALID_HANDLE_VALUE) {
		errno = dx_w_errno(err);
		return -1;
	}
	if (flags & (O_NOFOLLOW | O_DIRECTORY)) {
		dx_w_stat_t st;
		int bad = 0;
		if (dx_w_stat_handle(h, &st) != 0) bad = errno;
		else if ((flags & O_NOFOLLOW) && S_ISLNK(st.st_mode)) bad = ELOOP;
		else if ((flags & O_DIRECTORY) && !S_ISDIR(st.st_mode)) bad = ENOTDIR;
		if (bad != 0) {
			CloseHandle(h);
			errno = bad;
			return -1;
		}
	}
	int fd = dx_w_fd_handle(h, dx_w_handle_kind(h));
	if (fd < 0) CloseHandle(h);
	return fd;
}

/* The handle of a descriptor that is a file on a disk; else NULL, with
 * ESPIPE: a pipe, a console and a socket have no positions. */
static HANDLE dx_w_disk(int fd) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return NULL;
	if (e.kind != DX_W_FILE || GetFileType(e.h) != FILE_TYPE_DISK) {
		errno = ESPIPE;
		return NULL;
	}
	return e.h;
}

static int64_t dx_w_lseek(int fd, int64_t off, int whence) {
	HANDLE h = dx_w_disk(fd);
	if (h == NULL) return -1;
	/* SEEK_SET, SEEK_CUR and SEEK_END are FILE_BEGIN, FILE_CURRENT and
	 * FILE_END by value. */
	if (whence < 0 || whence > 2) {
		errno = EINVAL;
		return -1;
	}
	LARGE_INTEGER to, at;
	to.QuadPart = off;
	if (!SetFilePointerEx(h, to, &at, (DWORD)whence)) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	return at.QuadPart;
}

/* A read or a write at an offset. Windows moves the file's position
 * when it does one, where POSIX leaves it, so the position is put back
 * afterwards: two tasks that mix these with plain reads of the same
 * descriptor at the same moment can see each other's position. */
static ssize_t dx_w_pio(int fd, void *p, size_t n, int64_t off, bool writing) {
	HANDLE h = dx_w_disk(fd);
	if (h == NULL) return -1;
	if (off < 0) {
		errno = EINVAL;
		return -1;
	}
	if (n > 0x40000000) n = 0x40000000;
	LARGE_INTEGER zero, was;
	zero.QuadPart = 0;
	bool keep = SetFilePointerEx(h, zero, &was, FILE_CURRENT);
	OVERLAPPED ov;
	memset(&ov, 0, sizeof ov);
	ov.Offset = (DWORD)(uint64_t)off;
	ov.OffsetHigh = (DWORD)((uint64_t)off >> 32);
	DWORD done = 0;
	BOOL ok = writing ? WriteFile(h, p, (DWORD)n, &done, &ov) : ReadFile(h, p, (DWORD)n, &done, &ov);
	DWORD err = GetLastError();
	if (keep) SetFilePointerEx(h, was, NULL, FILE_BEGIN);
	if (!ok) {
		if (!writing && err == ERROR_HANDLE_EOF) return 0;
		errno = dx_w_errno(err);
		return -1;
	}
	return (ssize_t)done;
}

static ssize_t dx_w_pread(int fd, void *p, size_t n, int64_t off) { return dx_w_pio(fd, p, n, off, false); }
static ssize_t dx_w_pwrite(int fd, const void *p, size_t n, int64_t off) { return dx_w_pio(fd, (void *)(uintptr_t)p, n, off, true); }

/* The length is set without moving the position, as ftruncate does. */
static int dx_w_ftruncate(int fd, int64_t size) {
	HANDLE h = dx_w_disk(fd);
	if (h == NULL) return -1;
	if (size < 0) {
		errno = EINVAL;
		return -1;
	}
	FILE_END_OF_FILE_INFO info;
	info.EndOfFile.QuadPart = size;
	if (!SetFileInformationByHandle(h, FileEndOfFileInfo, &info, sizeof info)) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	return 0;
}

/* A descriptor opened for reading has nothing of its own to flush, and
 * Windows refuses to be asked: that is success, as it is on POSIX. */
static int dx_w_fsync(int fd) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	if (e.kind != DX_W_FILE) {
		errno = EINVAL;
		return -1;
	}
	if (!FlushFileBuffers(e.h) && GetLastError() != ERROR_ACCESS_DENIED) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	return 0;
}

/* A lock on the whole file. Unlike flock's it is not advice: while it
 * is held exclusively no other handle can read or write the file at
 * all. Without LOCK_NB the call waits on its thread. */
static BOOL dx_w_lock_range(HANDLE h, int kind, bool wait) {
	OVERLAPPED ov;
	memset(&ov, 0, sizeof ov);
	if (kind == 0) return UnlockFileEx(h, 0, MAXDWORD, MAXDWORD, &ov) || GetLastError() == ERROR_NOT_LOCKED;
	DWORD flags = (kind == LOCK_EX ? LOCKFILE_EXCLUSIVE_LOCK : 0) | (wait ? 0 : LOCKFILE_FAIL_IMMEDIATELY);
	return LockFileEx(h, flags, 0, MAXDWORD, MAXDWORD, &ov);
}

/* A descriptor holds one lock, and asking for the other kind trades
 * it, as flock does: the lock held is let go and the new one taken,
 * which is not one step there either. When the new one cannot be had
 * the old one is asked for again. Windows itself would count a second
 * lock on top of the first and refuse an exclusive one over a
 * descriptor's own shared one. */
static int dx_w_flock(int fd, int op) {
	HANDLE h = dx_w_disk(fd);
	if (h == NULL) return -1;
	int want = (op & LOCK_UN) ? 0 : (op & LOCK_EX) ? LOCK_EX : (op & LOCK_SH) ? LOCK_SH : -1;
	if (want < 0) {
		errno = EINVAL;
		return -1;
	}
	pthread_mutex_lock(&dx_w_fds.mu);
	int held = fd < dx_w_fds.n ? dx_w_fds.v[fd].lock : 0;
	pthread_mutex_unlock(&dx_w_fds.mu);
	if (want == held) return 0;
	if (held != 0) dx_w_lock_range(h, 0, false);
	int now = want;
	DWORD err = 0;
	if (want != 0 && !dx_w_lock_range(h, want, (op & LOCK_NB) == 0)) {
		err = GetLastError();
		now = held != 0 && dx_w_lock_range(h, held, false) ? held : 0;
	}
	pthread_mutex_lock(&dx_w_fds.mu);
	if (fd < dx_w_fds.n && dx_w_fds.v[fd].kind == DX_W_FILE) dx_w_fds.v[fd].lock = now;
	pthread_mutex_unlock(&dx_w_fds.mu);
	if (now != want) {
		errno = err == ERROR_LOCK_VIOLATION || err == ERROR_IO_PENDING ? EWOULDBLOCK : dx_w_errno(err);
		return -1;
	}
	return 0;
}

/* ts[0] is the access time and ts[1] the modification time; either may
 * be UTIME_OMIT, to be left as it is. */
static int dx_w_futimens(int fd, const struct timespec ts[2]) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	if (e.kind != DX_W_FILE) {
		errno = EINVAL;
		return -1;
	}
	FILETIME at = dx_w_ns_filetime((int64_t)ts[0].tv_sec * 1000000000LL + ts[0].tv_nsec);
	FILETIME mt = dx_w_ns_filetime((int64_t)ts[1].tv_sec * 1000000000LL + ts[1].tv_nsec);
	if (!SetFileTime(e.h, NULL, ts[0].tv_nsec == UTIME_OMIT ? NULL : &at, ts[1].tv_nsec == UTIME_OMIT ? NULL : &mt)) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	return 0;
}

static int dx_w_isatty(int fd) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return 0;
	if (e.kind != DX_W_CONSOLE) {
		errno = ENOTTY;
		return 0;
	}
	return 1;
}

/* A new file under a name that ends in XXXXXX, the six replaced by
 * random letters and digits; the file is made, never taken over. */
static int dx_w_mkstemp(char *name) {
	static const char set[] = "abcdefghijklmnopqrstuvwxyz0123456789";
	size_t n = strlen(name);
	if (n < 6 || strcmp(name + n - 6, "XXXXXX") != 0) {
		errno = EINVAL;
		return -1;
	}
	for (int tries = 0; tries < 100; tries++) {
		unsigned char r[6];
		dx_os_random(r, sizeof r);
		for (int i = 0; i < 6; i++) name[n - 6 + (size_t)i] = set[r[i] % 36];
		int fd = dx_w_open(name, O_RDWR | O_CREAT | O_EXCL, 0600);
		if (fd >= 0 || errno != EEXIST) return fd;
	}
	errno = EEXIST;
	return -1;
}

/* Every file reads as owned by user -1 and group -1, there being no
 * numeric owners, and -1 is also how chown is told to leave an id as
 * it is: restoring a file to the owner it reads as having changes
 * nothing and succeeds. Giving it to anybody is what nobody may do
 * here: EPERM, as for a user who is not root on POSIX. */
static int dx_w_chown(const char *path, unsigned uid, unsigned gid) {
	dx_w_stat_t st;
	if (dx_w_lstat(path, &st) != 0) return -1;
	if (uid != (unsigned)-1 || gid != (unsigned)-1) {
		errno = EPERM;
		return -1;
	}
	return 0;
}

static int dx_w_fchown(int fd, unsigned uid, unsigned gid) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	if (uid != (unsigned)-1 || gid != (unsigned)-1) {
		errno = EPERM;
		return -1;
	}
	return 0;
}

static int dx_w_mkfifo(const char *path, int mode) {
	DX_UNUSED(path);
	DX_UNUSED(mode);
	errno = ENOSYS;
	return -1;
}

static struct timespec dx_w_filetime_ts(FILETIME ft) {
	int64_t ns = dx_w_filetime_ns(ft);
	struct timespec ts;
	ts.tv_sec = (time_t)(ns >= 0 ? ns / 1000000000LL : -((-ns + 999999999LL) / 1000000000LL));
	ts.tv_nsec = (long)(ns - (int64_t)ts.tv_sec * 1000000000LL);
	return ts;
}

static void dx_w_stat_fill(dx_w_stat_t *st, DWORD attrs, DWORD tag, uint64_t size, FILETIME mtime, FILETIME atime, FILETIME ctime) {
	memset(st, 0, sizeof *st);
	st->st_nlink = 1;
	st->st_uid = st->st_gid = -1;
	st->st_blksize = 4096;
	bool ro = (attrs & FILE_ATTRIBUTE_READONLY) != 0;
	if ((attrs & FILE_ATTRIBUTE_REPARSE_POINT) && (tag == DX_W_TAG_SYMLINK || tag == DX_W_TAG_MOUNT_POINT)) {
		st->st_mode = S_IFLNK | 0777;
	} else if (attrs & FILE_ATTRIBUTE_DIRECTORY) {
		st->st_mode = S_IFDIR | (ro ? 0555 : 0777);
	} else {
		st->st_mode = S_IFREG | (ro ? 0444 : 0666);
		st->st_size = (int64_t)size;
	}
	st->st_blocks = (st->st_size + 511) / 512;
	st->st_mtim = dx_w_filetime_ts(mtime);
	st->st_atim = dx_w_filetime_ts(atime);
	st->st_ctim = dx_w_filetime_ts(ctime);
}

static int dx_w_stat_handle(HANDLE h, dx_w_stat_t *st) {
	BY_HANDLE_FILE_INFORMATION bi;
	if (!GetFileInformationByHandle(h, &bi)) {
		errno = dx_w_errno(GetLastError());
		return -1;
	}
	DWORD tag = 0;
	if (bi.dwFileAttributes & FILE_ATTRIBUTE_REPARSE_POINT) {
		FILE_ATTRIBUTE_TAG_INFO ti;
		if (GetFileInformationByHandleEx(h, FileAttributeTagInfo, &ti, sizeof ti)) tag = ti.ReparseTag;
	}
	dx_w_stat_fill(st, bi.dwFileAttributes, tag, (uint64_t)bi.nFileSizeHigh << 32 | bi.nFileSizeLow, bi.ftLastWriteTime, bi.ftLastAccessTime, bi.ftCreationTime);
	st->st_nlink = bi.nNumberOfLinks;
	st->st_ino = (uint64_t)bi.nFileIndexHigh << 32 | bi.nFileIndexLow;
	st->st_dev = bi.dwVolumeSerialNumber;
	return 0;
}

/* stat follows a symbolic link or a junction to what it names; lstat
 * reports the link. A file that cannot be opened even to be asked
 * about (another program holds it to itself) is described by its
 * directory entry. */
static int dx_w_stat_path(const char *path, dx_w_stat_t *st, bool follow) {
	wchar_t *w = dx_w_path(path);
	if (w == NULL) return -1;
	HANDLE h = CreateFileW(w, FILE_READ_ATTRIBUTES, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, NULL, OPEN_EXISTING,
		FILE_FLAG_BACKUP_SEMANTICS | (follow ? 0 : FILE_FLAG_OPEN_REPARSE_POINT), NULL);
	if (h != INVALID_HANDLE_VALUE) {
		free(w);
		int r = dx_w_stat_handle(h, st);
		int e = errno;
		CloseHandle(h);
		errno = e;
		return r;
	}
	DWORD err = GetLastError();
	if (err == ERROR_ACCESS_DENIED || err == ERROR_SHARING_VIOLATION) {
		WIN32_FIND_DATAW fd;
		HANDLE f = FindFirstFileW(w, &fd);
		if (f != INVALID_HANDLE_VALUE) {
			FindClose(f);
			free(w);
			dx_w_stat_fill(st, fd.dwFileAttributes, fd.dwReserved0, (uint64_t)fd.nFileSizeHigh << 32 | fd.nFileSizeLow, fd.ftLastWriteTime, fd.ftLastAccessTime, fd.ftCreationTime);
			return 0;
		}
	}
	free(w);
	errno = dx_w_errno(err);
	return -1;
}

static int dx_w_stat(const char *path, dx_w_stat_t *st) { return dx_w_stat_path(path, st, true); }
static int dx_w_lstat(const char *path, dx_w_stat_t *st) { return dx_w_stat_path(path, st, false); }

static int dx_w_fstat(int fd, dx_w_stat_t *st) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return -1;
	memset(st, 0, sizeof *st);
	st->st_uid = st->st_gid = -1;
	st->st_nlink = 1;
	switch (e.kind) {
	case DX_W_SOCKET: st->st_mode = S_IFSOCK | 0666; return 0;
	case DX_W_PIPE: st->st_mode = S_IFIFO | 0666; return 0;
	case DX_W_CONSOLE:
	case DX_W_NUL: st->st_mode = S_IFCHR | 0666; return 0;
	}
	if (GetFileType(e.h) != FILE_TYPE_DISK) {
		st->st_mode = S_IFCHR | 0666;
		return 0;
	}
	return dx_w_stat_handle(e.h, st);
}

struct dx_w_dir {
	HANDLE h;
	WIN32_FIND_DATAW first;
	bool have_first, done;
	dx_w_dirent ent;
};

static dx_w_dir *dx_w_opendir(const char *path) {
	size_t n = strlen(path);
	char *pattern = malloc(n + 3);
	if (pattern == NULL) {
		errno = ENOMEM;
		return NULL;
	}
	memcpy(pattern, path, n);
	if (n > 0 && path[n - 1] != '/' && path[n - 1] != '\\' && path[n - 1] != ':') pattern[n++] = '\\';
	pattern[n++] = '*';
	pattern[n] = 0;
	wchar_t *w = n == 1 ? NULL : dx_w_path(pattern);
	if (n == 1) errno = ENOENT;
	free(pattern);
	if (w == NULL) return NULL;
	dx_w_dir *d = calloc(1, sizeof *d);
	if (d == NULL) {
		free(w);
		errno = ENOMEM;
		return NULL;
	}
	d->h = FindFirstFileW(w, &d->first);
	DWORD err = GetLastError();
	free(w);
	if (d->h == INVALID_HANDLE_VALUE) {
		/* The root of a drive has no entries of its own names. */
		if (err == ERROR_FILE_NOT_FOUND || err == ERROR_NO_MORE_FILES) {
			d->done = true;
			return d;
		}
		free(d);
		errno = dx_w_errno(err);
		return NULL;
	}
	d->have_first = true;
	return d;
}

static dx_w_dirent *dx_w_readdir(dx_w_dir *d) {
	if (d->done) return NULL;
	WIN32_FIND_DATAW fd;
	if (d->have_first) {
		fd = d->first;
		d->have_first = false;
	} else if (!FindNextFileW(d->h, &fd)) {
		DWORD err = GetLastError();
		d->done = true;
		if (err != ERROR_NO_MORE_FILES) errno = dx_w_errno(err);
		return NULL;
	}
	size_t len;
	char *s = dx_w_utf8(fd.cFileName, wcslen(fd.cFileName), &len);
	if (s == NULL) return NULL;
	if (len >= sizeof d->ent.d_name) len = sizeof d->ent.d_name - 1;
	if ((fd.dwFileAttributes & FILE_ATTRIBUTE_REPARSE_POINT) && (fd.dwReserved0 == DX_W_TAG_SYMLINK || fd.dwReserved0 == DX_W_TAG_MOUNT_POINT)) d->ent.d_type = DT_LNK;
	else d->ent.d_type = (fd.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) ? DT_DIR : DT_REG;
	memcpy(d->ent.d_name, s, len);
	d->ent.d_name[len] = 0;
	free(s);
	return &d->ent;
}

static int dx_w_closedir(dx_w_dir *d) {
	if (d->h != INVALID_HANDLE_VALUE) FindClose(d->h);
	free(d);
	return 0;
}

/* Runs a call that takes one path; 0, or -1 with errno. */
#define DX_W_PATH_CALL(path, call)                 \
	do {                                           \
		wchar_t *w = dx_w_path(path);              \
		if (w == NULL) return -1;                  \
		BOOL ok = (call);                          \
		DWORD err = GetLastError();                \
		free(w);                                   \
		if (!ok) {                                 \
			errno = dx_w_errno(err);               \
			return -1;                             \
		}                                          \
		return 0;                                  \
	} while (0)

static int dx_w_mkdir(const char *path, int mode) {
	DX_UNUSED(mode);
	DX_W_PATH_CALL(path, CreateDirectoryW(w, NULL));
}

static int dx_w_rmdir(const char *path) { DX_W_PATH_CALL(path, RemoveDirectoryW(w)); }
static int dx_w_chdir(const char *path) { DX_W_PATH_CALL(path, SetCurrentDirectoryW(w)); }

/* Windows keeps one permission of a file that chmod can set: whether
 * it may be written. A mode without the owner's write bit makes the
 * file read-only, any other makes it writable, and the rest of the
 * mode is not kept. A directory is left alone: read-only means
 * something else for one, and would keep it from being removed. */
static int dx_w_chmod(const char *path, int mode) {
	wchar_t *w = dx_w_path(path);
	if (w == NULL) return -1;
	DWORD attrs = GetFileAttributesW(w);
	BOOL ok = attrs != INVALID_FILE_ATTRIBUTES;
	if (ok && !(attrs & FILE_ATTRIBUTE_DIRECTORY)) {
		DWORD want = (mode & 0200) ? attrs & ~(DWORD)FILE_ATTRIBUTE_READONLY : attrs | FILE_ATTRIBUTE_READONLY;
		if (want != attrs) ok = SetFileAttributesW(w, want);
	}
	DWORD err = GetLastError();
	free(w);
	if (!ok) {
		errno = dx_w_errno(err);
		return -1;
	}
	return 0;
}

/* The one use deox.c has for it: the modification time of the path
 * itself, a link not followed, the access time left alone. */
static int dx_w_utimensat(int dirfd, const char *path, const struct timespec ts[2], int flags) {
	DX_UNUSED(dirfd);
	wchar_t *w = dx_w_path(path);
	if (w == NULL) return -1;
	HANDLE h = CreateFileW(w, FILE_WRITE_ATTRIBUTES, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, NULL, OPEN_EXISTING,
		FILE_FLAG_BACKUP_SEMANTICS | ((flags & AT_SYMLINK_NOFOLLOW) ? FILE_FLAG_OPEN_REPARSE_POINT : 0), NULL);
	DWORD err = GetLastError();
	free(w);
	if (h == INVALID_HANDLE_VALUE) {
		errno = dx_w_errno(err);
		return -1;
	}
	FILETIME mt = dx_w_ns_filetime((int64_t)ts[1].tv_sec * 1000000000LL + ts[1].tv_nsec);
	BOOL ok = SetFileTime(h, NULL, NULL, &mt);
	err = GetLastError();
	CloseHandle(h);
	if (!ok) {
		errno = dx_w_errno(err);
		return -1;
	}
	return 0;
}

/* A file that is read-only is deleted all the same, as unlink does
 * where the directory is what must be writable; and a link to a
 * directory, which Windows keeps as a directory, is removed as one. */
static int dx_w_unlink(const char *path) {
	wchar_t *w = dx_w_path(path);
	if (w == NULL) return -1;
	BOOL ok = DeleteFileW(w);
	DWORD err = GetLastError();
	if (!ok && err == ERROR_ACCESS_DENIED) {
		DWORD attrs = GetFileAttributesW(w);
		if (attrs != INVALID_FILE_ATTRIBUTES && (attrs & FILE_ATTRIBUTE_DIRECTORY)) {
			if (attrs & FILE_ATTRIBUTE_REPARSE_POINT) {
				ok = RemoveDirectoryW(w);
				err = GetLastError();
			} else {
				err = ERROR_ACCESS_DENIED;
				free(w);
				errno = EISDIR;
				return -1;
			}
		} else if (attrs != INVALID_FILE_ATTRIBUTES && (attrs & FILE_ATTRIBUTE_READONLY)) {
			SetFileAttributesW(w, attrs & ~(DWORD)FILE_ATTRIBUTE_READONLY);
			ok = DeleteFileW(w);
			err = GetLastError();
			if (!ok) SetFileAttributesW(w, attrs);
		}
	}
	free(w);
	if (!ok) {
		errno = dx_w_errno(err);
		return -1;
	}
	return 0;
}

/* A rename as POSIX does it: the new name is taken over even while
 * another handle holds the file that had it open, which goes on
 * reading what it opened. Windows 10 (1607) and later do this when
 * asked through the file's handle; MoveFileExW, which is what there is
 * elsewhere and on file systems that will not, refuses to replace an
 * open file. False when it could not be done this way. */
static BOOL dx_w_rename_posix(const wchar_t *from, const wchar_t *to) {
	/* FILE_RENAME_INFO as FileRenameInfoEx (22) reads it: flags where
	 * the older form has a boolean. */
	typedef struct {
		DWORD flags;
		HANDLE root;
		DWORD name_bytes;
		WCHAR name[1];
	} rename_info;
	DWORD need = GetFullPathNameW(to, 0, NULL, NULL);
	if (need == 0 || need > 32767) return FALSE;
	size_t size = sizeof(rename_info) + (size_t)need * sizeof(WCHAR);
	rename_info *info = calloc(1, size);
	if (info == NULL) return FALSE;
	DWORD got = GetFullPathNameW(to, need, info->name, NULL);
	BOOL ok = got > 0 && got < need;
	if (ok) {
		HANDLE h = CreateFileW(from, DELETE | SYNCHRONIZE, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, NULL, OPEN_EXISTING,
			FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT, NULL);
		ok = h != INVALID_HANDLE_VALUE;
		if (ok) {
			info->flags = 0x1 | 0x2; /* FILE_RENAME_FLAG_REPLACE_IF_EXISTS | FILE_RENAME_FLAG_POSIX_SEMANTICS */
			info->name_bytes = got * sizeof(WCHAR);
			ok = SetFileInformationByHandle(h, (FILE_INFO_BY_HANDLE_CLASS)22, info, (DWORD)size);
			CloseHandle(h);
		}
	}
	free(info);
	return ok;
}

static int dx_w_rename(const char *from, const char *to) {
	wchar_t *a = dx_w_path(from);
	if (a == NULL) return -1;
	wchar_t *b = dx_w_path(to);
	if (b == NULL) {
		free(a);
		return -1;
	}
	BOOL ok = dx_w_rename_posix(a, b) || MoveFileExW(a, b, MOVEFILE_REPLACE_EXISTING);
	DWORD err = GetLastError();
	free(a);
	free(b);
	if (!ok) {
		errno = dx_w_errno(err);
		return -1;
	}
	return 0;
}

static int dx_w_link(const char *from, const char *to) {
	wchar_t *a = dx_w_path(from);
	if (a == NULL) return -1;
	wchar_t *b = dx_w_path(to);
	if (b == NULL) {
		free(a);
		return -1;
	}
	BOOL ok = CreateHardLinkW(b, a, NULL);
	DWORD err = GetLastError();
	free(a);
	free(b);
	if (!ok) {
		errno = dx_w_errno(err);
		return -1;
	}
	return 0;
}

static int dx_w_truncate(const char *path, int64_t size) {
	wchar_t *w = dx_w_path(path);
	if (w == NULL) return -1;
	HANDLE h = CreateFileW(w, GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, NULL, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
	DWORD err = GetLastError();
	free(w);
	if (h == INVALID_HANDLE_VALUE) {
		errno = dx_w_errno(err);
		return -1;
	}
	LARGE_INTEGER pos;
	pos.QuadPart = size;
	BOOL ok = SetFilePointerEx(h, pos, NULL, FILE_BEGIN) && SetEndOfFile(h);
	err = GetLastError();
	CloseHandle(h);
	if (!ok) {
		errno = dx_w_errno(err);
		return -1;
	}
	return 0;
}

/* A symbolic link on Windows says whether it names a directory, so the
 * target is looked at, from the link's own directory, when the link is
 * made; one whose target is not there yet is a link to a file. Making
 * one needs the right to (an administrator, or Developer Mode, which
 * the flag below asks for): without it the error is EPERM. The target
 * is kept with backslashes, which is the only separator a link's
 * target may have. */
static int dx_w_symlink(const char *target, const char *link) {
	wchar_t *l = dx_w_path(link);
	if (l == NULL) return -1;
	wchar_t *t = dx_w_wide(target, strlen(target));
	if (t == NULL) {
		free(l);
		return -1;
	}
	for (wchar_t *c = t; *c != 0; c++) {
		if (*c == L'/') *c = L'\\';
	}
	DWORD flags = 0;
	bool absolute = t[0] == L'\\' || (t[0] != 0 && t[1] == L':');
	size_t dirlen = 0;
	for (size_t i = 0; l[i] != 0; i++) {
		if (l[i] == L'\\' || l[i] == L'/' || l[i] == L':') dirlen = i + 1;
	}
	wchar_t *probe = malloc((dirlen + wcslen(t) + 1) * sizeof(wchar_t));
	if (probe != NULL) {
		size_t k = absolute ? 0 : dirlen;
		memcpy(probe, l, k * sizeof(wchar_t));
		memcpy(probe + k, t, (wcslen(t) + 1) * sizeof(wchar_t));
		DWORD attrs = GetFileAttributesW(probe);
		if (attrs != INVALID_FILE_ATTRIBUTES && (attrs & FILE_ATTRIBUTE_DIRECTORY)) flags |= 0x1; /* SYMBOLIC_LINK_FLAG_DIRECTORY */
		free(probe);
	}
	/* SYMBOLIC_LINK_FLAG_ALLOW_UNPRIVILEGED_CREATE; a Windows that does
	 * not know the flag refuses it, and is asked again without. */
	BOOL ok = CreateSymbolicLinkW(l, t, flags | 0x2);
	DWORD err = GetLastError();
	if (!ok && err == ERROR_INVALID_PARAMETER) {
		ok = CreateSymbolicLinkW(l, t, flags);
		err = GetLastError();
	}
	free(l);
	free(t);
	if (!ok) {
		errno = dx_w_errno(err);
		return -1;
	}
	return 0;
}

/* The layout DeviceIoControl fills for FSCTL_GET_REPARSE_POINT; it is
 * in the driver kit's headers, not the SDK's. */
typedef struct dx_w_reparse {
	ULONG tag;
	USHORT len, reserved;
	USHORT subst_off, subst_len, print_off, print_len;
	union {
		struct {
			ULONG flags;
			WCHAR path[1];
		} symlink;
		struct {
			WCHAR path[1];
		} mount;
	} u;
} dx_w_reparse;

/* The target of a symbolic link, or of a junction, which is read as
 * the link it behaves as. */
static ssize_t dx_w_readlink(const char *path, char *buf, size_t cap) {
	wchar_t *w = dx_w_path(path);
	if (w == NULL) return -1;
	HANDLE h = CreateFileW(w, 0, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, NULL, OPEN_EXISTING,
		FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT, NULL);
	DWORD err = GetLastError();
	free(w);
	if (h == INVALID_HANDLE_VALUE) {
		errno = dx_w_errno(err);
		return -1;
	}
	static const size_t max = 16384; /* MAXIMUM_REPARSE_DATA_BUFFER_SIZE */
	dx_w_reparse *r = malloc(max);
	if (r == NULL) {
		CloseHandle(h);
		errno = ENOMEM;
		return -1;
	}
	DWORD got = 0;
	BOOL ok = DeviceIoControl(h, FSCTL_GET_REPARSE_POINT, NULL, 0, r, (DWORD)max, &got, NULL);
	err = GetLastError();
	CloseHandle(h);
	const WCHAR *base = NULL;
	if (ok && r->tag == DX_W_TAG_SYMLINK) base = r->u.symlink.path;
	else if (ok && r->tag == DX_W_TAG_MOUNT_POINT) base = r->u.mount.path;
	if (base == NULL) {
		free(r);
		errno = ok ? EINVAL : dx_w_errno(err);
		return -1;
	}
	/* The name for people when there is one; else the name for the
	 * system, without the prefix that says it is one. */
	const WCHAR *name = base + r->print_off / sizeof(WCHAR);
	size_t n = r->print_len / sizeof(WCHAR);
	if (n == 0) {
		name = base + r->subst_off / sizeof(WCHAR);
		n = r->subst_len / sizeof(WCHAR);
		if (n >= 4 && wcsncmp(name, L"\\??\\", 4) == 0) name += 4, n -= 4;
	}
	if ((const char *)(name + n) > (const char *)r + got) {
		free(r);
		errno = EIO;
		return -1;
	}
	size_t len;
	char *s = dx_w_utf8(name, n, &len);
	free(r);
	if (s == NULL) return -1;
	/* A relative target comes back with slashes, which is how the
	 * program wrote it and how an archive made here is read anywhere:
	 * the backslashes are Windows' own spelling, put there when the
	 * link was made (dx_w_symlink). An absolute one, with its drive or
	 * its share, is a Windows path and is left as one. */
	if (len > 0 && s[0] != '\\' && !(len > 1 && s[1] == ':')) {
		for (size_t i = 0; i < len; i++) {
			if (s[i] == '\\') s[i] = '/';
		}
	}
	if (len > cap) len = cap;
	memcpy(buf, s, len);
	free(s);
	return (ssize_t)len;
}

/* The wide path is on the heap, as long as the call says it is: a
 * buffer for the longest, 32767 characters, is a frame of 64 KiB, over
 * the 32 KiB the runtime's functions may take (framesplit's limit),
 * and getcwd runs on the stack of whichever task calls it (#2439).
 * The directory can change between the two calls: then it is asked
 * again, for its new length. */
static char *dx_w_getcwd(char *buf, size_t cap) {
	wchar_t *w = NULL;
	DWORD n = 0;
	for (DWORD want = GetCurrentDirectoryW(0, NULL); want != 0;) {
		wchar_t *grown = realloc(w, (size_t)want * sizeof(wchar_t));
		if (grown == NULL) {
			free(w);
			errno = ENOMEM;
			return NULL;
		}
		w = grown;
		n = GetCurrentDirectoryW(want, w);
		if (n < want) break; /* written, n characters before the NUL */
		want = n;            /* grown since: the size it needs now */
	}
	if (n == 0) {
		errno = dx_w_errno(GetLastError());
		free(w);
		return NULL;
	}
	size_t len;
	char *s = dx_w_utf8(w, n, &len);
	free(w);
	if (s == NULL) return NULL;
	if (len >= cap) {
		free(s);
		errno = ERANGE;
		return NULL;
	}
	memcpy(buf, s, len + 1);
	free(s);
	return buf;
}

/* The value is the caller's until its thread asks for another. */
static char *dx_w_getenv(const char *name) {
	static __thread char *last;
	wchar_t *w = dx_w_wide(name, strlen(name));
	if (w == NULL) return NULL;
	wchar_t small[512], *val = small;
	SetLastError(0);
	DWORD n = GetEnvironmentVariableW(w, small, 512);
	if (n >= 512) {
		val = malloc(((size_t)n + 1) * sizeof(wchar_t));
		if (val != NULL) n = GetEnvironmentVariableW(w, val, n + 1);
	}
	char *out = NULL;
	if (val != NULL && (n > 0 || GetLastError() != ERROR_ENVVAR_NOT_FOUND)) out = dx_w_utf8(val, n, NULL);
	if (val != small) free(val);
	free(w);
	free(last);
	last = out;
	return out;
}

/* ------------------------------------------------------------------ */
/* The console as a terminal (std/term)                                */

/* A console has two handles where a terminal has one descriptor: its
 * input, which has the modes of a keyboard (lines, echo), and its
 * screen, which has a size and decides whether escape sequences are
 * obeyed. Each call works on what the descriptor it is given is, and
 * finds the screen for itself where a size is asked of the input.
 * There are no pseudo-terminals here (the pty functions of deox.c answer
 * ENOSYS) and no signal for a window that changed size. */
static bool dx_w_console(int fd, HANDLE *h, DWORD *mode) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return false;
	if (e.kind != DX_W_CONSOLE || !GetConsoleMode(e.h, mode)) {
		errno = ENOTTY;
		return false;
	}
	*h = e.h;
	return true;
}

int dx_rt_term_isatty(int fd) {
	HANDLE h;
	DWORD mode;
	return dx_w_console(fd, &h, &mode) ? 1 : 0;
}

int dx_rt_term_get_size(int fd, int *rows, int *cols) {
	HANDLE h;
	DWORD mode;
	if (!dx_w_console(fd, &h, &mode)) return errno;
	CONSOLE_SCREEN_BUFFER_INFO info;
	BOOL ok = GetConsoleScreenBufferInfo(h, &info);
	if (!ok) {
		/* The input side: the screen is asked by its own name. */
		HANDLE out = CreateFileW(L"CONOUT$", GENERIC_READ | GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE, NULL, OPEN_EXISTING, 0, NULL);
		if (out == INVALID_HANDLE_VALUE) return dx_w_errno(GetLastError());
		ok = GetConsoleScreenBufferInfo(out, &info);
		DWORD err = GetLastError();
		CloseHandle(out);
		if (!ok) return dx_w_errno(err);
	}
	/* The window, which is what is seen; the buffer behind it scrolls. */
	*rows = info.srWindow.Bottom - info.srWindow.Top + 1;
	*cols = info.srWindow.Right - info.srWindow.Left + 1;
	return 0;
}

/* The size of a console window is its user's to set. */
int dx_rt_term_set_size(int fd, int rows, int cols) {
	DX_UNUSED(rows);
	DX_UNUSED(cols);
	HANDLE h;
	DWORD mode;
	if (!dx_w_console(fd, &h, &mode)) return errno;
	return ENOSYS;
}

/* What is saved of a console is the mode word of the handle. */
int dx_rt_term_get(int fd, dx_string *saved) {
	HANDLE h;
	DWORD mode;
	if (!dx_w_console(fd, &h, &mode)) return errno;
	*saved = dx_str_from((const char *)&mode, sizeof mode);
	return 0;
}

int dx_rt_term_set(int fd, dx_string saved) {
	HANDLE h;
	DWORD mode;
	if (!dx_w_console(fd, &h, &mode)) return errno;
	if (saved.len != sizeof mode) return EINVAL;
	memcpy(&mode, dx_str_data(saved), sizeof mode);
	return SetConsoleMode(h, mode) ? 0 : dx_w_errno(GetLastError());
}

/* Raw: keys as they are typed, no line editing, no echo, Ctrl-C a
 * byte like any other, and the keys that are not characters (arrows,
 * function keys) as the escape sequences a terminal sends. On the
 * screen's handle it is the other half: sequences written are obeyed
 * and a line feed is only that. */
int dx_rt_term_raw(int fd) {
	HANDLE h;
	DWORD mode;
	if (!dx_w_console(fd, &h, &mode)) return errno;
	CONSOLE_SCREEN_BUFFER_INFO info;
	if (GetConsoleScreenBufferInfo(h, &info)) {
		mode |= ENABLE_PROCESSED_OUTPUT | ENABLE_VIRTUAL_TERMINAL_PROCESSING | DISABLE_NEWLINE_AUTO_RETURN;
	} else {
		mode &= ~(DWORD)(ENABLE_LINE_INPUT | ENABLE_ECHO_INPUT | ENABLE_PROCESSED_INPUT);
		mode |= ENABLE_VIRTUAL_TERMINAL_INPUT;
	}
	return SetConsoleMode(h, mode) ? 0 : dx_w_errno(GetLastError());
}

int dx_rt_term_echo(int fd, int on) {
	HANDLE h;
	DWORD mode;
	if (!dx_w_console(fd, &h, &mode)) return errno;
	/* Echo is the line editor's: Windows refuses it without lines. */
	if (on) mode |= ENABLE_ECHO_INPUT | ENABLE_LINE_INPUT;
	else mode &= ~(DWORD)ENABLE_ECHO_INPUT;
	return SetConsoleMode(h, mode) ? 0 : dx_w_errno(GetLastError());
}

/* The signal a changed window sends, or 0 for none: none. */
int dx_rt_term_winch(void) { return 0; }

/* ------------------------------------------------------------------ */
/* Time                                                                */

static int dx_w_clock_gettime(int clock, struct timespec *ts) {
	if (clock == CLOCK_MONOTONIC) {
		static LARGE_INTEGER freq;
		LARGE_INTEGER now;
		if (freq.QuadPart == 0) QueryPerformanceFrequency(&freq);
		QueryPerformanceCounter(&now);
		ts->tv_sec = (time_t)(now.QuadPart / freq.QuadPart);
		ts->tv_nsec = (long)((now.QuadPart % freq.QuadPart) * 1000000000LL / freq.QuadPart);
		return 0;
	}
	FILETIME ft;
	GetSystemTimePreciseAsFileTime(&ft);
	int64_t ns = dx_w_filetime_ns(ft);
	ts->tv_sec = (time_t)(ns / 1000000000LL);
	ts->tv_nsec = (long)(ns % 1000000000LL);
	return 0;
}

/* Local time is the time zone Windows is set to, with the rules it
 * has for the year asked about (they change, and Windows keeps the
 * years apart). An instant no rule can be had for is taken as UTC. */
dx_int dx_rt_local_offset(dx_int secs) {
	/* What a FILETIME and a SYSTEMTIME can hold: years 1601 to 30827. */
	if (secs < -11644473600LL || secs > 910692730085LL) return 0;
	FILETIME ft = dx_w_ns_filetime(0);
	int64_t ticks = (int64_t)((uint64_t)ft.dwHighDateTime << 32 | ft.dwLowDateTime) + secs * 10000000LL;
	ft.dwLowDateTime = (DWORD)(uint64_t)ticks;
	ft.dwHighDateTime = (DWORD)((uint64_t)ticks >> 32);
	SYSTEMTIME utc, local;
	TIME_ZONE_INFORMATION tz;
	FILETIME lft;
	if (!FileTimeToSystemTime(&ft, &utc) || !GetTimeZoneInformationForYear(utc.wYear, NULL, &tz) ||
	    !SystemTimeToTzSpecificLocalTime(&tz, &utc, &local) || !SystemTimeToFileTime(&local, &lft))
		return 0;
	int64_t lticks = (int64_t)((uint64_t)lft.dwHighDateTime << 32 | lft.dwLowDateTime);
	return (dx_int)((lticks - ticks) / 10000000LL);
}

/* ------------------------------------------------------------------ */
/* Sockets                                                             */

static int dx_w_sock_fail(void) {
	errno = dx_w_sockerr(WSAGetLastError());
	return -1;
}

/* A new socket under a number; it is not handed to child processes. */
static int dx_w_fd_socket(SOCKET s) {
	SetHandleInformation((HANDLE)s, HANDLE_FLAG_INHERIT, 0);
	dx_w_fd e;
	memset(&e, 0, sizeof e);
	e.kind = DX_W_SOCKET;
	e.s = s;
	int fd = dx_w_fd_new(e);
	if (fd < 0) closesocket(s);
	return fd;
}

static int dx_w_socket(int family, int type, int proto) {
	SOCKET s = WSASocketW(family, type, proto, NULL, 0, WSA_FLAG_OVERLAPPED | WSA_FLAG_NO_HANDLE_INHERIT);
	if (s == INVALID_SOCKET) return dx_w_sock_fail();
	if (type == SOCK_DGRAM) {
		/* Otherwise a datagram that reached no one makes the next
		 * receive on this socket fail with a reset (SIO_UDP_CONNRESET). */
		BOOL off = FALSE;
		DWORD got = 0;
		WSAIoctl(s, _WSAIOW(IOC_VENDOR, 12), &off, sizeof off, NULL, 0, &got, NULL, NULL);
	}
	return dx_w_fd_socket(s);
}

#define DX_W_SOCK(fd, s)                              \
	dx_w_fd e_;                                       \
	if (!dx_w_fd_get(fd, &e_)) return -1;             \
	if (e_.kind != DX_W_SOCKET) {                     \
		errno = ENOTSOCK;                             \
		return -1;                                    \
	}                                                 \
	SOCKET s = e_.s

static int dx_w_bind(int fd, const struct sockaddr *sa, socklen_t len) {
	DX_W_SOCK(fd, s);
	return bind(s, sa, len) == 0 ? 0 : dx_w_sock_fail();
}

static int dx_w_listen(int fd, int backlog) {
	DX_W_SOCK(fd, s);
	return listen(s, backlog) == 0 ? 0 : dx_w_sock_fail();
}

static int dx_w_accept(int fd, struct sockaddr *sa, socklen_t *len) {
	DX_W_SOCK(fd, s);
	SOCKET c = accept(s, sa, len);
	if (c == INVALID_SOCKET) return dx_w_sock_fail();
	return dx_w_fd_socket(c);
}

/* A connection that cannot be made at once is in progress, which is
 * what POSIX calls it. */
static int dx_w_connect(int fd, const struct sockaddr *sa, socklen_t len) {
	DX_W_SOCK(fd, s);
	if (connect(s, sa, len) == 0) return 0;
	int e = WSAGetLastError();
	errno = e == WSAEWOULDBLOCK ? EINPROGRESS : dx_w_sockerr(e);
	return -1;
}

static int dx_w_getsockopt(int fd, int level, int name, void *val, socklen_t *len) {
	DX_W_SOCK(fd, s);
	if (getsockopt(s, level, name, val, len) != 0) return dx_w_sock_fail();
	/* The error a socket holds is a Winsock one. */
	if (level == SOL_SOCKET && name == SO_ERROR && *len == (socklen_t)sizeof(int)) *(int *)val = dx_w_sockerr(*(int *)val);
	return 0;
}

/* SO_REUSEADDR is not passed on. On POSIX it lets a listener take an
 * address a closed one left moments ago, which Windows allows without
 * being asked; on Windows it would let a second program bind the very
 * address this one is listening on, and take its connections. */
static int dx_w_setsockopt(int fd, int level, int name, const void *val, socklen_t len) {
	DX_W_SOCK(fd, s);
	if (level == SOL_SOCKET && name == SO_REUSEADDR) return 0;
	return setsockopt(s, level, name, val, len) == 0 ? 0 : dx_w_sock_fail();
}

static int dx_w_getsockname(int fd, struct sockaddr *sa, socklen_t *len) {
	DX_W_SOCK(fd, s);
	return getsockname(s, sa, len) == 0 ? 0 : dx_w_sock_fail();
}

static int dx_w_shutdown(int fd, int how) {
	DX_W_SOCK(fd, s);
	return shutdown(s, how) == 0 ? 0 : dx_w_sock_fail();
}

static int dx_w_getpeername(int fd, struct sockaddr *sa, socklen_t *len) {
	DX_W_SOCK(fd, s);
	return getpeername(s, sa, len) == 0 ? 0 : dx_w_sock_fail();
}

static ssize_t dx_w_sendto(int fd, const void *p, size_t n, int flags, const struct sockaddr *sa, socklen_t len) {
	DX_W_SOCK(fd, s);
	if (n > INT_MAX) n = INT_MAX;
	int r = sendto(s, p, (int)n, flags, sa, len);
	return r == SOCKET_ERROR ? dx_w_sock_fail() : r;
}

static ssize_t dx_w_recvfrom(int fd, void *p, size_t n, int flags, struct sockaddr *sa, socklen_t *len) {
	DX_W_SOCK(fd, s);
	if (n > INT_MAX) n = INT_MAX;
	int r = recvfrom(s, p, (int)n, flags, sa, len);
	if (r == SOCKET_ERROR) {
		/* A datagram longer than the buffer is cut to it, as on POSIX. */
		if (WSAGetLastError() == WSAEMSGSIZE) return (ssize_t)n;
		return dx_w_sock_fail();
	}
	return r;
}

/* ------------------------------------------------------------------ */
/* Readiness poller                                                    */

/* A first poller, and a plain one: the poller thread asks select about
 * every socket somebody waits on. Winsock's select has no limit on the
 * number of sockets but looks at each of them on every call, and every
 * new wait interrupts it (through a datagram socket that sends to
 * itself) so that the sets are made again: it costs a system call or
 * two a wait and time in proportion to the sockets waited on. The
 * poller Windows is built for hands the kernel each read and write to
 * finish (I/O completion ports); the one that keeps this runtime's
 * shape asks the socket driver for readiness directly (AFD_POLL, as
 * wepoll does). Either would replace this section and nothing else.
 *
 * A pipe has no readiness to ask for. One somebody waits on makes the
 * poller come back every millisecond or so (as the system's clock
 * allows, which may be 15 ms) to look: a pipe with bytes in it, or
 * with its other end closed, is ready to read, and one waited on for
 * writing is told to try again. */
typedef struct dx_w_want {
	int want;      /* DX_WAIT_* bits; 0 when nobody waits */
	uint64_t mark; /* what the event carries */
	int kind;
	SOCKET s;
	HANDLE h;
} dx_w_want;

typedef struct dx_w_fdset {
	u_int count;
	SOCKET v[1];
} dx_w_fdset;

typedef struct dx_w_ready {
	SOCKET s;
	int fd, dirs;
} dx_w_ready;

static struct {
	pthread_mutex_t mu;
	dx_w_want *v;
	int n;
	SOCKET wake;
	struct sockaddr_in wake_addr;
	bool waiting, woken;
	uint64_t stops[8];
	int nstops;
	/* The poller thread's own. */
	dx_w_fdset *sets[3];
	dx_w_ready *ready;
	int cap;
} dx_w_poll = { .mu = PTHREAD_MUTEX_INITIALIZER };

static bool dx_os_poll_open(void) {
	SOCKET s = WSASocketW(AF_INET, SOCK_DGRAM, 0, NULL, 0, WSA_FLAG_OVERLAPPED | WSA_FLAG_NO_HANDLE_INHERIT);
	if (s == INVALID_SOCKET) return false;
	struct sockaddr_in a;
	memset(&a, 0, sizeof a);
	a.sin_family = AF_INET;
	a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
	int len = sizeof a;
	u_long on = 1;
	if (bind(s, (struct sockaddr *)&a, sizeof a) != 0 || getsockname(s, (struct sockaddr *)&a, &len) != 0 || ioctlsocket(s, FIONBIO, &on) != 0) {
		closesocket(s);
		return false;
	}
	dx_w_poll.wake = s;
	dx_w_poll.wake_addr = a;
	return true;
}

/* Has the poller make its sets again. Under dx_w_poll.mu. */
static void dx_w_poll_wake_locked(void) {
	if (!dx_w_poll.waiting || dx_w_poll.woken) return;
	dx_w_poll.woken = true;
	sendto(dx_w_poll.wake, "", 1, 0, (struct sockaddr *)&dx_w_poll.wake_addr, sizeof dx_w_poll.wake_addr);
}

static int dx_os_poll_arm(int fd, int want, int dir, uint64_t mark) {
	DX_UNUSED(dir);
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return EBADF;
	if (e.kind != DX_W_SOCKET && e.kind != DX_W_PIPE) return EPERM;
	pthread_mutex_lock(&dx_w_poll.mu);
	if (fd >= dx_w_poll.n) {
		int n = dx_w_poll.n ? dx_w_poll.n : 64;
		while (n <= fd) n *= 2;
		dx_w_want *v = realloc(dx_w_poll.v, (size_t)n * sizeof *v);
		if (v == NULL) {
			pthread_mutex_unlock(&dx_w_poll.mu);
			return ENOMEM;
		}
		memset(v + dx_w_poll.n, 0, (size_t)(n - dx_w_poll.n) * sizeof *v);
		dx_w_poll.v = v;
		dx_w_poll.n = n;
	}
	dx_w_want *w = &dx_w_poll.v[fd];
	w->want = want;
	w->mark = mark;
	w->kind = e.kind;
	w->s = e.s;
	w->h = e.h;
	dx_w_poll_wake_locked();
	pthread_mutex_unlock(&dx_w_poll.mu);
	return 0;
}

static void dx_os_poll_disarm(int fd, int want, int dir, uint64_t mark) {
	DX_UNUSED(dir);
	pthread_mutex_lock(&dx_w_poll.mu);
	if (fd >= 0 && fd < dx_w_poll.n) {
		dx_w_poll.v[fd].want = want;
		dx_w_poll.v[fd].mark = mark;
	}
	pthread_mutex_unlock(&dx_w_poll.mu);
}

/* fd is being closed: select must not be left holding its socket. */
static void dx_w_poll_forget(int fd) {
	pthread_mutex_lock(&dx_w_poll.mu);
	if (fd >= 0 && fd < dx_w_poll.n && dx_w_poll.v[fd].want != 0) {
		dx_w_poll.v[fd].want = 0;
		dx_w_poll_wake_locked();
	}
	pthread_mutex_unlock(&dx_w_poll.mu);
}

/* The runtime's own pipes that the POSIX half watches for good are the
 * profiler's, which is not here. */
__attribute__((unused)) static bool dx_os_poll_watch(int fd, uint64_t mark) {
	DX_UNUSED(fd);
	DX_UNUSED(mark);
	return false;
}

static void dx_os_poll_stop(uint64_t mark) {
	pthread_mutex_lock(&dx_w_poll.mu);
	if (dx_w_poll.nstops < 8) dx_w_poll.stops[dx_w_poll.nstops++] = mark;
	/* Whether it is in select or about to be: the datagram waits. */
	dx_w_poll.woken = true;
	sendto(dx_w_poll.wake, "", 1, 0, (struct sockaddr *)&dx_w_poll.wake_addr, sizeof dx_w_poll.wake_addr);
	pthread_mutex_unlock(&dx_w_poll.mu);
}

static int dx_w_ready_cmp(const void *a, const void *b) {
	SOCKET x = ((const dx_w_ready *)a)->s, y = ((const dx_w_ready *)b)->s;
	return x < y ? -1 : x > y;
}

/* Adds dirs to the entry of s among the n sorted ones. */
static void dx_w_ready_mark(dx_w_ready *v, int n, SOCKET s, int dirs) {
	int lo = 0, hi = n;
	while (lo < hi) {
		int mid = lo + (hi - lo) / 2;
		if (v[mid].s < s) lo = mid + 1; else hi = mid;
	}
	if (lo < n && v[lo].s == s) v[lo].dirs |= dirs;
}

static int dx_os_poll_wait(dx_os_pollev *evs, int max) {
	pthread_mutex_lock(&dx_w_poll.mu);
	if (dx_w_poll.nstops > 0) {
		int n = 0;
		while (dx_w_poll.nstops > 0 && n < max) {
			evs[n].mark = dx_w_poll.stops[--dx_w_poll.nstops];
			evs[n].dirs = DX_WAIT_READ;
			evs[n].err = 0;
			n++;
		}
		pthread_mutex_unlock(&dx_w_poll.mu);
		return n;
	}
	/* Room for every descriptor and the waking socket. */
	if (dx_w_poll.cap < dx_w_poll.n + 1) {
		int cap = dx_w_poll.n + 1;
		for (int i = 0; i < 3; i++) {
			dx_w_poll.sets[i] = realloc(dx_w_poll.sets[i], sizeof(dx_w_fdset) + (size_t)cap * sizeof(SOCKET));
			if (dx_w_poll.sets[i] == NULL) dx_panic_cstr("out of memory");
		}
		dx_w_poll.ready = realloc(dx_w_poll.ready, (size_t)cap * sizeof *dx_w_poll.ready);
		if (dx_w_poll.ready == NULL) dx_panic_cstr("out of memory");
		dx_w_poll.cap = cap;
	}
	dx_w_fdset *rs = dx_w_poll.sets[0], *ws = dx_w_poll.sets[1], *es = dx_w_poll.sets[2];
	dx_w_ready *ready = dx_w_poll.ready;
	rs->count = ws->count = es->count = 0;
	rs->v[rs->count++] = dx_w_poll.wake;
	int nready = 0, npipes = 0;
	for (int fd = 0; fd < dx_w_poll.n; fd++) {
		dx_w_want *w = &dx_w_poll.v[fd];
		if (w->want == 0) continue;
		if (w->kind != DX_W_SOCKET) {
			npipes++;
			continue;
		}
		if (w->want & DX_WAIT_READ) rs->v[rs->count++] = w->s;
		if (w->want & DX_WAIT_WRITE) {
			/* A connection that failed is an exception, not a write. */
			ws->v[ws->count++] = w->s;
			es->v[es->count++] = w->s;
		}
		ready[nready].s = w->s;
		ready[nready].fd = fd;
		ready[nready].dirs = 0;
		nready++;
	}
	dx_w_poll.waiting = true;
	pthread_mutex_unlock(&dx_w_poll.mu);

	struct timeval tick = { 0, 1000 };
	int r = select(0, (fd_set *)rs, ws->count ? (fd_set *)ws : NULL, es->count ? (fd_set *)es : NULL, npipes ? &tick : NULL);
	int serr = r == SOCKET_ERROR ? WSAGetLastError() : 0;

	pthread_mutex_lock(&dx_w_poll.mu);
	dx_w_poll.waiting = false;
	if (r == SOCKET_ERROR) {
		/* A socket was closed under select: the next sets are without
		 * it. Anything else must not spin. */
		pthread_mutex_unlock(&dx_w_poll.mu);
		if (serr != WSAENOTSOCK) Sleep(1);
		return -1;
	}
	if (dx_w_poll.woken) {
		char buf[64];
		while (recv(dx_w_poll.wake, buf, sizeof buf, 0) > 0) {}
		dx_w_poll.woken = false;
	}
	qsort(ready, (size_t)nready, sizeof *ready, dx_w_ready_cmp);
	for (u_int i = 0; i < rs->count; i++) dx_w_ready_mark(ready, nready, rs->v[i], DX_WAIT_READ);
	for (u_int i = 0; ws->count && i < ws->count; i++) dx_w_ready_mark(ready, nready, ws->v[i], DX_WAIT_WRITE);
	for (u_int i = 0; es->count && i < es->count; i++) dx_w_ready_mark(ready, nready, es->v[i], DX_WAIT_READ | DX_WAIT_WRITE);
	int n = 0;
	for (int i = 0; i < nready && n < max; i++) {
		if (ready[i].dirs == 0) continue;
		dx_w_want *w = &dx_w_poll.v[ready[i].fd];
		/* Withdrawn, or closed and made again, while select was asked. */
		if (w->want == 0 || w->kind != DX_W_SOCKET || w->s != ready[i].s) continue;
		evs[n].mark = w->mark;
		evs[n].dirs = ready[i].dirs;
		evs[n].err = 0;
		n++;
		w->want = 0;
	}
	for (int fd = 0; npipes > 0 && fd < dx_w_poll.n && n < max; fd++) {
		dx_w_want *w = &dx_w_poll.v[fd];
		if (w->want == 0 || w->kind != DX_W_PIPE) continue;
		int dirs = w->want & DX_WAIT_WRITE;
		DWORD avail = 0;
		if ((w->want & DX_WAIT_READ) && (!PeekNamedPipe(w->h, NULL, 0, NULL, &avail, NULL) || avail > 0)) dirs |= DX_WAIT_READ;
		if (dirs == 0) continue;
		evs[n].mark = w->mark;
		evs[n].dirs = dirs;
		evs[n].err = 0;
		n++;
		w->want = 0;
	}
	pthread_mutex_unlock(&dx_w_poll.mu);
	return n > 0 ? n : -1;
}

/* ------------------------------------------------------------------ */
/* Start, processors, stacks, randomness                               */

static UINT dx_w_console_cp;
static LONG WINAPI dx_w_crash(EXCEPTION_POINTERS *ep);

static void dx_w_console_restore(void) {
	if (dx_w_console_cp != 0) SetConsoleOutputCP(dx_w_console_cp);
}

/* A debugger that is watching gets the process where it stands. */
__attribute__((noreturn)) static void dx_w_abort(void) {
	fflush(stderr);
	if (IsDebuggerPresent()) DebugBreak();
	dx_w_console_restore();
	TerminateProcess(GetCurrentProcess(), 3);
	for (;;) Sleep(INFINITE);
}

/* The arguments are read from the command line Windows keeps, which
 * is UTF-16, and not from main's argv, which the C runtime has put
 * through the code page of the process: a name outside that code page
 * would arrive as question marks. */
static void dx_w_args(void) {
	const wchar_t *line = GetCommandLineW();
	size_t len;
	char *s = dx_w_utf8(line, wcslen(line), &len);
	if (s == NULL) return;
	dx_wt_buf out = { NULL, 0, 0, false };
	int argc = dx_wt_split_cmdline(s, len, &out);
	free(s);
	char **argv = out.bad ? NULL : calloc((size_t)argc + 1, sizeof(char *));
	if (argv == NULL) return;
	char *p = out.p;
	for (int i = 0; i < argc; i++) {
		argv[i] = p;
		p += strlen(p) + 1;
	}
	dx_argc = argc;
	dx_argv = argv;
}

static void dx_os_init(void) {
	WSADATA wsa;
	if (WSAStartup(MAKEWORD(2, 2), &wsa) != 0) dx_panic_cstr("cannot start Winsock");
	/* No dialog box when the program crashes or aborts: the message on
	 * standard error is the report. */
	SetErrorMode(SEM_FAILCRITICALERRORS | SEM_NOGPFAULTERRORBOX | SEM_NOOPENFILEERRORBOX);
	SetUnhandledExceptionFilter(dx_w_crash);
	/* Bytes are bytes: no translation of line ends by the C runtime. */
	_setmode(0, _O_BINARY);
	_setmode(1, _O_BINARY);
	_setmode(2, _O_BINARY);
	/* What the C runtime itself prints (a panic's message) is UTF-8;
	 * the console is told so, and told back at the end. */
	UINT cp = GetConsoleOutputCP();
	if (cp != 0 && cp != CP_UTF8 && SetConsoleOutputCP(CP_UTF8)) {
		dx_w_console_cp = cp;
		atexit(dx_w_console_restore);
	}
	static const DWORD std[3] = { STD_INPUT_HANDLE, STD_OUTPUT_HANDLE, STD_ERROR_HANDLE };
	for (int i = 0; i < 3; i++) {
		HANDLE h = GetStdHandle(std[i]);
		/* A console obeys the escape sequences every other terminal
		 * does (colours, the cursor) once it is told to. */
		DWORD mode;
		if (i > 0 && h != NULL && h != INVALID_HANDLE_VALUE && GetConsoleMode(h, &mode)) SetConsoleMode(h, mode | ENABLE_VIRTUAL_TERMINAL_PROCESSING);
		if (dx_w_fd_handle(h, dx_w_handle_kind(h)) != i) dx_panic_cstr("cannot set up the standard streams");
	}
	dx_w_args();
}

#if defined(DX_LIB) && !defined(DX_SIM)
/* Windows has no SIGPIPE: a write to a closed pipe or socket is an
 * error already. */
static void dx_os_lib_threads(bool begin) {
	(void)begin;
}
#endif

static int dx_os_ncpu(void) {
	DWORD n = GetActiveProcessorCount(ALL_PROCESSOR_GROUPS);
	return n > 0 && n < 4096 ? (int)n : 1;
}

static void dx_os_pause(void) {
	Sleep(INFINITE);
}

/* Windows gives address space back only as it was reserved, so a block
 * cannot be made aligned by reserving more and cutting the ends off.
 * The larger reservation is made to find a place, given back, and the
 * aligned block inside it reserved by address; another thread may take
 * the place in between, and then it is done again. The memory is
 * committed: a task's stack has no guard page for the system to grow
 * it by, the prologue check of generated code being what finds its
 * end (SPEC §6.1). */
static void *dx_os_stack_map(size_t size, size_t align) {
	if (size > SIZE_MAX - align) return NULL;
	for (int tries = 0; tries < 64; tries++) {
		char *m = VirtualAlloc(NULL, size + align, MEM_RESERVE, PAGE_NOACCESS);
		if (m == NULL) return NULL;
		char *s = (char *)(((uintptr_t)m + align - 1) & ~(uintptr_t)(align - 1));
		VirtualFree(m, 0, MEM_RELEASE);
		void *p = VirtualAlloc(s, size, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
		if (p != NULL) return p;
	}
	return NULL;
}

static void dx_os_stack_unmap(void *stack, size_t size) {
	DX_UNUSED(size);
	VirtualFree(stack, 0, MEM_RELEASE);
}

/* The pages stay committed and may be taken back by the system, their
 * contents with them. */
static void dx_os_stack_release(void *stack, size_t size) {
	VirtualAlloc(stack, size, MEM_RESET, PAGE_READWRITE);
}

static void dx_os_random(unsigned char *buf, size_t n) {
	while (n > 0) {
		ULONG chunk = n > 0x40000000 ? 0x40000000 : (ULONG)n;
		NTSTATUS st = BCryptGenRandom(NULL, buf, chunk, BCRYPT_USE_SYSTEM_PREFERRED_RNG);
		if (st != 0) dx_random_failed("BCryptGenRandom", EIO);
		buf += chunk;
		n -= chunk;
	}
}

/* ------------------------------------------------------------------ */
/* Context switching                                                   */

/* The Windows x64 convention: arguments in rcx, rdx, r8, r9; rbx, rbp,
 * rdi, rsi, r12 to r15 and xmm6 to xmm15 kept by the callee. A switch
 * also moves the three words of the thread's information block that
 * say where the stack is (deox_os_windows.h). It keeps the stack pointer
 * where it found it, so the tables that describe it to the system's
 * unwinder are those of a function with no frame. */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_ctx_switch) "\n"
	".p2align 4\n"
	DX_SYM(dx_ctx_switch) ":\n"
	"	movq %rbx, 0(%rcx)\n"
	"	movq %rbp, 8(%rcx)\n"
	"	movq %rdi, 16(%rcx)\n"
	"	movq %rsi, 24(%rcx)\n"
	"	movq %r12, 32(%rcx)\n"
	"	movq %r13, 40(%rcx)\n"
	"	movq %r14, 48(%rcx)\n"
	"	movq %r15, 56(%rcx)\n"
	"	movq %rsp, 64(%rcx)\n"
	"	movq %gs:0x08, %rax\n"
	"	movq %rax, 72(%rcx)\n"
	"	movq %gs:0x10, %rax\n"
	"	movq %rax, 80(%rcx)\n"
	"	movq %gs:0x1478, %rax\n"
	"	movq %rax, 88(%rcx)\n"
	"	movups %xmm6, 96(%rcx)\n"
	"	movups %xmm7, 112(%rcx)\n"
	"	movups %xmm8, 128(%rcx)\n"
	"	movups %xmm9, 144(%rcx)\n"
	"	movups %xmm10, 160(%rcx)\n"
	"	movups %xmm11, 176(%rcx)\n"
	"	movups %xmm12, 192(%rcx)\n"
	"	movups %xmm13, 208(%rcx)\n"
	"	movups %xmm14, 224(%rcx)\n"
	"	movups %xmm15, 240(%rcx)\n"
	"	movups 96(%rdx), %xmm6\n"
	"	movups 112(%rdx), %xmm7\n"
	"	movups 128(%rdx), %xmm8\n"
	"	movups 144(%rdx), %xmm9\n"
	"	movups 160(%rdx), %xmm10\n"
	"	movups 176(%rdx), %xmm11\n"
	"	movups 192(%rdx), %xmm12\n"
	"	movups 208(%rdx), %xmm13\n"
	"	movups 224(%rdx), %xmm14\n"
	"	movups 240(%rdx), %xmm15\n"
	"	movq 72(%rdx), %rax\n"
	"	movq %rax, %gs:0x08\n"
	"	movq 80(%rdx), %rax\n"
	"	movq %rax, %gs:0x10\n"
	"	movq 88(%rdx), %rax\n"
	"	movq %rax, %gs:0x1478\n"
	"	movq 0(%rdx), %rbx\n"
	"	movq 8(%rdx), %rbp\n"
	"	movq 16(%rdx), %rdi\n"
	"	movq 24(%rdx), %rsi\n"
	"	movq 32(%rdx), %r12\n"
	"	movq 40(%rdx), %r13\n"
	"	movq 48(%rdx), %r14\n"
	"	movq 56(%rdx), %r15\n"
	"	movq 64(%rdx), %rsp\n"
	"	ret\n");

_Static_assert(offsetof(dx_ctx, rsp) == 64 && offsetof(dx_ctx, stack_base) == 72 && offsetof(dx_ctx, xmm) == 96 && sizeof(dx_ctx) == 256, "dx_ctx is laid out as dx_ctx_switch reads it");

/* void dx_w_call_on_stack(void *sp, void (*fn)(void *), void *arg):
 * calls fn(arg) with the stack pointer at sp and returns on the
 * original stack, which the frame pointer carries across the call. */
void dx_w_call_on_stack(void *sp, void (*fn)(void *), void *arg);

__asm__(
	".text\n"
	".globl " DX_SYM(dx_w_call_on_stack) "\n"
	".def " DX_SYM(dx_w_call_on_stack) "; .scl 2; .type 32; .endef\n"
	".seh_proc " DX_SYM(dx_w_call_on_stack) "\n"
	".p2align 4\n"
	DX_SYM(dx_w_call_on_stack) ":\n"
	"	pushq %rbp\n"
	"	.seh_pushreg %rbp\n"
	"	movq %rsp, %rbp\n"
	"	.seh_setframe %rbp, 0\n"
	"	.seh_endprologue\n"
	"	leaq -32(%rcx), %rsp\n"
	"	movq %r8, %rcx\n"
	"	callq *%rdx\n"
	"	movq %rbp, %rsp\n"
	"	popq %rbp\n"
	"	ret\n"
	"	.seh_endproc\n");

typedef struct dx_w_stackinfo {
	uint64_t base, limit, dealloc;
} dx_w_stackinfo;

/* The thread's information block is where gs points; read and written
 * in place, so that it is the block of whatever thread this is now. */
static inline dx_w_stackinfo dx_w_tib_get(void) {
	dx_w_stackinfo s;
	__asm__ volatile("movq %%gs:0x08, %0\n\tmovq %%gs:0x10, %1\n\tmovq %%gs:0x1478, %2" : "=&r"(s.base), "=&r"(s.limit), "=&r"(s.dealloc));
	return s;
}

static inline void dx_w_tib_set(dx_w_stackinfo s) {
	__asm__ volatile("movq %0, %%gs:0x08\n\tmovq %1, %%gs:0x10\n\tmovq %2, %%gs:0x1478" : : "r"(s.base), "r"(s.limit), "r"(s.dealloc) : "memory");
}

/* The stack sp is in is told from what the runtime knows: the current
 * task's (which dx_with_stack has already made the new one), else the
 * worker thread's own, where foreign calls run, else a stack of the
 * default size that a thread of C's own borrowed for a callback. The
 * thread's information block is pointed at it for the call and back
 * afterwards. A task may come back from fn on another thread
 * (dx_with_stack), so the block is found afresh after the call; the
 * thread's own stack is left on the thread it belongs to, and what the
 * system grew it by meanwhile is kept for the next call there. */
__attribute__((noinline)) void dx_call_on_stack(void *sp, void (*fn)(void *), void *arg) {
	uintptr_t a = (uintptr_t)sp;
	dx_w_stackinfo saved = dx_w_tib_get(), to;
	dx_worker *w = dx_cur_worker;
	dx_task *t = w == NULL ? NULL : w->current;
	bool system = false;
	if (t != NULL && a - (uintptr_t)t->stack <= t->stack_size) {
		to.limit = to.dealloc = (uint64_t)(uintptr_t)t->stack;
		to.base = to.limit + t->stack_size;
	} else if (w != NULL && a >= w->ctx.stack_dealloc && a <= w->ctx.stack_base) {
		to.base = w->ctx.stack_base;
		to.limit = w->ctx.stack_limit;
		to.dealloc = w->ctx.stack_dealloc;
		system = true;
	} else {
		to.limit = to.dealloc = (uint64_t)((a - 1) & ~dx_stack_mask);
		to.base = to.limit + dx_sched.stack_size;
	}
	dx_w_tib_set(to);
	dx_w_call_on_stack(sp, fn, arg);
	if (system) w->ctx.stack_limit = dx_w_tib_get().limit;
	dx_w_tib_set(saved);
}

/* int dx_stack_strip(void): every general register but rax is returned
 * as it was found, and so are xmm0 to xmm5, which the C function's own
 * calls (the thread-local it reads may be an emulated one) are free to
 * use and the prologue that called this still holds arguments in; the
 * other vector registers are the callee's to keep in any case. The
 * stack pointer may be at any alignment on entry. */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_stack_strip) "\n"
	".p2align 4\n"
	DX_SYM(dx_stack_strip) ":\n"
	"	pushq %rbp\n"
	"	movq %rsp, %rbp\n"
	"	pushq %rcx\n"
	"	pushq %rdx\n"
	"	pushq %rsi\n"
	"	pushq %rdi\n"
	"	pushq %r8\n"
	"	pushq %r9\n"
	"	pushq %r10\n"
	"	pushq %r11\n"
	"	subq $128, %rsp\n"
	"	andq $-16, %rsp\n"
	"	movups %xmm0, 32(%rsp)\n"
	"	movups %xmm1, 48(%rsp)\n"
	"	movups %xmm2, 64(%rsp)\n"
	"	movups %xmm3, 80(%rsp)\n"
	"	movups %xmm4, 96(%rsp)\n"
	"	movups %xmm5, 112(%rsp)\n"
	"	leaq 16(%rbp), %rcx\n"
	"	callq " DX_SYM(dx_stack_strip_c) "\n"
	"	movups 32(%rsp), %xmm0\n"
	"	movups 48(%rsp), %xmm1\n"
	"	movups 64(%rsp), %xmm2\n"
	"	movups 80(%rsp), %xmm3\n"
	"	movups 96(%rsp), %xmm4\n"
	"	movups 112(%rsp), %xmm5\n"
	"	leaq -64(%rbp), %rsp\n"
	"	popq %r11\n"
	"	popq %r10\n"
	"	popq %r9\n"
	"	popq %r8\n"
	"	popq %rdi\n"
	"	popq %rsi\n"
	"	popq %rdx\n"
	"	popq %rcx\n"
	"	popq %rbp\n"
	"	ret\n");

/* ------------------------------------------------------------------ */
/* Panic stack traces                                                  */

/* The frames come from the system's unwinder, which reads the tables
 * every x64 function has, so no frame pointers are needed. */
static int dx_os_backtrace(void **pcs, int max) {
	return (int)RtlCaptureStackBackTrace(1, (DWORD)max, pcs, NULL);
}

/* The names come from the symbol table gcc and clang leave in the
 * executable (a stripped program has none and its trace names
 * nothing), and for a program built with -g the files and lines from
 * its DWARF line table. Windows loads neither: they are read from the
 * file, once, when a trace, a profile or a task dump first asks
 * (dx_w_exe_ready), and no more of it than those tables
 * (deox_os_wintext.h). */
static struct {
	dx_wt_once once; /* dx_w_exe_ready */
	bool loaded;
	dx_wt_pe pe;
	uint64_t base; /* where the program is loaded */
	dx_bt_image lines;
} dx_w_exe;

static bool dx_w_read_at(void *ctx, uint64_t off, void *buf, size_t n) {
	HANDLE h = ctx;
	LARGE_INTEGER pos;
	pos.QuadPart = (LONGLONG)off;
	DWORD got = 0;
	return n <= 0x7fffffff && SetFilePointerEx(h, pos, NULL, FILE_BEGIN) && ReadFile(h, buf, (DWORD)n, &got, NULL) && got == n;
}

/* A debug section, read whole; NULL when it is absent, or larger than
 * a line table has any business being. */
static const uint8_t *dx_w_section(HANDLE h, dx_wt_pe_section sec) {
	if (sec.size == 0 || sec.size > (256u << 20)) return NULL;
	uint8_t *p = malloc(sec.size);
	if (p != NULL && !dx_w_read_at(h, sec.off, p, sec.size)) {
		free(p);
		p = NULL;
	}
	return p;
}

/* Run once, by dx_w_exe_ready. */
static void dx_w_exe_load(void) {
	/* Static: 32768 wide characters on the stack were a frame of 64
	 * KiB, over the runtime's 32 KiB, on the stack of the task whose
	 * panic or fault is traced (#2439); and the heap may be what failed,
	 * out of memory or a fault inside malloc with its lock held, where a
	 * malloc here would lose the trace its names or wait forever. This
	 * runs once, in one call (dx_w_exe_ready), so one buffer serves. The
	 * sections read below are malloc'd, as before: without them the
	 * trace has no files and lines. */
	static wchar_t path[32768];
	DWORD plen = GetModuleFileNameW(NULL, path, 32768);
	if (plen == 0 || plen >= 32768) return;
	HANDLE h = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, NULL, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
	if (h == INVALID_HANDLE_VALUE) return;
	if (dx_wt_pe_load(dx_w_read_at, h, &dx_w_exe.pe)) {
		dx_w_exe.loaded = true;
		dx_w_exe.base = (uint64_t)(uintptr_t)GetModuleHandleW(NULL);
		dx_w_exe.lines.line = dx_w_section(h, dx_w_exe.pe.line);
		dx_w_exe.lines.linesz = dx_w_exe.lines.line ? dx_w_exe.pe.line.size : 0;
		dx_w_exe.lines.line_str = dx_w_section(h, dx_w_exe.pe.line_str);
		dx_w_exe.lines.line_strsz = dx_w_exe.lines.line_str ? dx_w_exe.pe.line_str.size : 0;
		dx_w_exe.lines.debug_str = dx_w_section(h, dx_w_exe.pe.debug_str);
		dx_w_exe.lines.debug_strsz = dx_w_exe.lines.debug_str ? dx_w_exe.pe.debug_str.size : 0;
	}
	CloseHandle(h);
}

/* Whether the tables are loaded, loading them if no call has yet. A
 * panic's trace asks under the trace's lock, a profile written at exit
 * and a task dump under none, from whatever thread they run on (#2444):
 * the first call loads; one that comes while the load is under way, on
 * another thread or in it (a fault taken there, traced), goes on
 * without the tables rather than wait (dx_wt_once_begin). */
static bool dx_w_exe_ready(void) {
	bool done;
	if (dx_wt_once_begin(&dx_w_exe.once, &done)) {
		dx_w_exe_load();
		dx_wt_once_end(&dx_w_exe.once);
		return dx_w_exe.loaded;
	}
	return done && dx_w_exe.loaded;
}

/* The line table of the program, and what to take from an address in
 * the running program to have the address the table speaks of: the
 * table was written for the base the program was linked for, and
 * Windows loads it where it likes. Asked by a panic's trace, a profile
 * and a task dump, from any thread (dx_w_exe_ready). */
static bool dx_os_bt_image(dx_bt_image *im, uintptr_t *bias) {
	if (!dx_w_exe_ready()) return false;
	*im = dx_w_exe.lines;
	*bias = (uintptr_t)(dx_w_exe.base - dx_w_exe.pe.image_base);
	return true;
}

/* The function whose code holds addr. An address in a system library
 * has no name here. Asked from any thread, as dx_os_bt_image is. */
static int dx_w_dladdr(const void *addr, dx_w_dl_info *info) {
	info->dli_sname = NULL;
	info->dli_saddr = NULL;
	uint64_t a = (uint64_t)(uintptr_t)addr;
	if (!dx_w_exe_ready() || a < dx_w_exe.base) return 0;
	uint32_t start = 0;
	const char *name = dx_wt_pe_symbol(&dx_w_exe.pe, a - dx_w_exe.base, &start);
	if (name == NULL) return 0;
	info->dli_sname = name;
	info->dli_saddr = (void *)(uintptr_t)(dx_w_exe.base + start);
	return 1;
}

/* A fault nothing handles (a wild pointer in foreign code, a stack run
 * out under C) ends the process; Windows would do it without a word on
 * standard error, so the words are written here first: what happened,
 * where, and the C functions on the way there, by the names the
 * executable has for them. */
static LONG WINAPI dx_w_crash(EXCEPTION_POINTERS *ep) {
	static LONG once;
	if (InterlockedExchange(&once, 1) != 0) return EXCEPTION_CONTINUE_SEARCH;
	const EXCEPTION_RECORD *r = ep->ExceptionRecord;
	const char *what = "exception";
	switch (r->ExceptionCode) {
	case EXCEPTION_ACCESS_VIOLATION: what = "access violation"; break;
	case EXCEPTION_STACK_OVERFLOW: what = "stack overflow"; break;
	case EXCEPTION_ILLEGAL_INSTRUCTION: what = "illegal instruction"; break;
	case EXCEPTION_INT_DIVIDE_BY_ZERO: what = "integer division by zero"; break;
	case EXCEPTION_IN_PAGE_ERROR: what = "page fault that could not be served"; break;
	}
	static char text[8192];
	dx_bt_buf b = { text, 0, sizeof text };
	char line[512];
	snprintf(line, sizeof line, "fatal: %s (0x%08lx) at %p; the program is loaded at %p\n", what, (unsigned long)r->ExceptionCode, r->ExceptionAddress, (void *)GetModuleHandleW(NULL));
	dx_bt_puts(&b, line);
	if (r->ExceptionCode == EXCEPTION_ACCESS_VIOLATION && r->NumberParameters >= 2) {
		snprintf(line, sizeof line, "  %s address %p\n", r->ExceptionInformation[0] == 1 ? "writing" : r->ExceptionInformation[0] == 8 ? "executing" : "reading", (void *)r->ExceptionInformation[1]);
		dx_bt_puts(&b, line);
	}
	void *pcs[48];
	int n = 1 + (int)RtlCaptureStackBackTrace(0, 47, pcs + 1, NULL);
	pcs[0] = r->ExceptionAddress;
	for (int i = 0; i < n; i++) {
		dx_w_dl_info info;
		/* A return address is past its call; the faulting one is exact. */
		const char *at = (const char *)pcs[i] - (i == 0 ? 0 : 1);
		if (!dx_w_dladdr(at, &info) || info.dli_sname == NULL) continue;
		snprintf(line, sizeof line, "  at %s+0x%llx\n", info.dli_sname, (unsigned long long)((uintptr_t)at - (uintptr_t)info.dli_saddr));
		dx_bt_puts(&b, line);
	}
	DWORD wrote;
	WriteFile(GetStdHandle(STD_ERROR_HANDLE), b.p, (DWORD)b.len, &wrote, NULL);
	dx_w_console_restore();
	return EXCEPTION_EXECUTE_HANDLER;
}

/* ------------------------------------------------------------------ */
/* Processes and signals                                               */

/* The children started and not yet waited for: Windows names a process
 * to its parent by a handle, and deox.h by a number. The handle keeps the
 * number from being given to another process meanwhile. */
static struct {
	pthread_mutex_t mu;
	struct {
		int pid;
		HANDLE h;
	} *v;
	int n, cap;
} dx_w_kids = { .mu = PTHREAD_MUTEX_INITIALIZER };

/* Handles are made inheritable only between here and CreateProcessW,
 * one spawn at a time: a child started by another task meanwhile would
 * otherwise take this one's pipes with it, and their reader would see
 * no end until that unrelated child was gone. */
static pthread_mutex_t dx_w_spawn_mu = PTHREAD_MUTEX_INITIALIZER;

static bool dx_w_exists(const wchar_t *path) {
	DWORD attrs = GetFileAttributesW(path);
	return attrs != INVALID_FILE_ATTRIBUTES && !(attrs & FILE_ATTRIBUTE_DIRECTORY);
}

/* Finds the program a command names, as the shell would but without
 * looking in the current directory: the name as it is when it has a
 * directory in it, else in each directory of PATH; with each extension
 * of PATHEXT (.com, .exe, .bat, .cmd unless it says otherwise) when the
 * name is not a file as given. NULL when there is none. */
static wchar_t *dx_w_find_program(const wchar_t *name) {
	size_t nlen = wcslen(name);
	bool has_dir = false, has_ext = false;
	for (size_t i = 0; i < nlen; i++) {
		if (name[i] == L'\\' || name[i] == L'/' || name[i] == L':') has_dir = true, has_ext = false;
		else if (name[i] == L'.') has_ext = true;
	}
	wchar_t pathext[1024], *path = NULL;
	DWORD n = GetEnvironmentVariableW(L"PATHEXT", pathext, 1024);
	if (n == 0 || n >= 1024) wcscpy(pathext, L".COM;.EXE;.BAT;.CMD");
	if (!has_dir) {
		n = GetEnvironmentVariableW(L"PATH", NULL, 0);
		path = calloc((size_t)n + 2, sizeof(wchar_t));
		if (path == NULL) return NULL;
		if (n > 0) GetEnvironmentVariableW(L"PATH", path, n + 1);
	}
	size_t cap = (path ? wcslen(path) : 0) + nlen + 1024 + 4;
	wchar_t *cand = malloc(cap * sizeof(wchar_t));
	if (cand == NULL) {
		free(path);
		return NULL;
	}
	const wchar_t *dir = path ? path : L"";
	for (;;) {
		const wchar_t *end = dir;
		while (*end != 0 && *end != L';') end++;
		size_t dlen = (size_t)(end - dir);
		/* A directory of PATH may stand in quotes. */
		if (dlen >= 2 && dir[0] == L'"' && dir[dlen - 1] == L'"') dir++, dlen -= 2;
		if (has_dir || dlen > 0) {
			size_t k = 0;
			if (!has_dir) {
				memcpy(cand, dir, dlen * sizeof(wchar_t));
				k = dlen;
				if (cand[k - 1] != L'\\' && cand[k - 1] != L'/') cand[k++] = L'\\';
			}
			memcpy(cand + k, name, (nlen + 1) * sizeof(wchar_t));
			k += nlen;
			if (has_ext && dx_w_exists(cand)) goto found;
			for (const wchar_t *e = pathext; *e != 0;) {
				const wchar_t *ee = e;
				while (*ee != 0 && *ee != L';') ee++;
				size_t elen = (size_t)(ee - e);
				if (elen > 0 && elen < 64) {
					memcpy(cand + k, e, elen * sizeof(wchar_t));
					cand[k + elen] = 0;
					if (dx_w_exists(cand)) goto found;
				}
				e = *ee ? ee + 1 : ee;
			}
		}
		if (has_dir || *end == 0) break;
		dir = end + 1;
	}
	free(cand);
	free(path);
	return NULL;
found:
	free(path);
	return cand;
}

static bool dx_w_ends_with(const wchar_t *s, const wchar_t *suffix) {
	size_t n = wcslen(s), m = wcslen(suffix);
	return n >= m && _wcsicmp(s + n - m, suffix) == 0;
}

/* The child's environment block: the given KEY=VALUE entries, then the
 * parent's whose keys they do not override; names compare without
 * regard to case, as Windows compares them. */
static wchar_t *dx_w_env_block(dx_list_raw *env) {
	dx_string *items = env->items;
	wchar_t *parent = GetEnvironmentStringsW();
	if (parent == NULL) return NULL;
	size_t total = 2;
	wchar_t **given = calloc(env->len + 1, sizeof(wchar_t *));
	bool ok = given != NULL;
	for (dx_size i = 0; ok && i < env->len; i++) {
		given[i] = dx_w_wide(dx_str_data(items[i]), items[i].len);
		if (given[i] == NULL) ok = false;
		else total += wcslen(given[i]) + 1;
	}
	for (const wchar_t *p = parent; *p != 0; p += wcslen(p) + 1) total += wcslen(p) + 1;
	wchar_t *block = ok ? malloc(total * sizeof(wchar_t)) : NULL;
	if (block != NULL) {
		size_t k = 0;
		for (dx_size i = 0; i < env->len; i++) {
			size_t n = wcslen(given[i]) + 1;
			memcpy(block + k, given[i], n * sizeof(wchar_t));
			k += n;
		}
		for (const wchar_t *p = parent; *p != 0; p += wcslen(p) + 1) {
			/* A name may begin with '=' (the per-drive directories). */
			const wchar_t *eq = wcschr(p + 1, L'=');
			size_t klen = eq ? (size_t)(eq - p) : wcslen(p);
			bool overridden = false;
			for (dx_size i = 0; i < env->len && !overridden; i++)
				overridden = wcslen(given[i]) > klen && given[i][klen] == L'=' && _wcsnicmp(given[i], p, klen) == 0;
			if (overridden) continue;
			size_t n = wcslen(p) + 1;
			memcpy(block + k, p, n * sizeof(wchar_t));
			k += n;
		}
		block[k++] = 0;
		/* A block must not be empty of entries and of its terminator. */
		if (k == 1) block[k++] = 0;
	}
	for (dx_size i = 0; given != NULL && i < env->len; i++) free(given[i]);
	free(given);
	FreeEnvironmentStringsW(parent);
	return block;
}

static bool dx_w_has_nul(dx_string s) {
	return s.len > 0 && memchr(dx_str_data(s), 0, s.len) != NULL;
}

/* An inheritable copy of what descriptor fd holds, for a child; NULL
 * with errno set. */
static HANDLE dx_w_inheritable_fd(int fd) {
	dx_w_fd e;
	if (!dx_w_fd_get(fd, &e)) return NULL;
	if (e.kind == DX_W_NUL) {
		errno = EBADF;
		return NULL;
	}
	HANDLE src = e.kind == DX_W_SOCKET ? (HANDLE)e.s : e.h, dst;
	HANDLE self = GetCurrentProcess();
	if (!DuplicateHandle(self, src, self, &dst, 0, TRUE, DUPLICATE_SAME_ACCESS)) {
		errno = dx_w_errno(GetLastError());
		return NULL;
	}
	return dst;
}

/* An inheritable copy of this process's standard stream which; NULL
 * when it has none, which the child then has none of either. */
static HANDLE dx_w_inheritable_std(DWORD which) {
	HANDLE h = GetStdHandle(which), dst;
	if (h == NULL || h == INVALID_HANDLE_VALUE) return NULL;
	HANDLE self = GetCurrentProcess();
	if (!DuplicateHandle(self, h, self, &dst, 0, TRUE, DUPLICATE_SAME_ACCESS)) return NULL;
	return dst;
}

/* Starts cmd, found on PATH. streams says what each of the child's
 * standard streams is (DX_STREAM_*, deox_sys.h): a pipe, whose end is
 * the parent's and given back in fds, non-blocking so reads and writes
 * park; this process's own; the null device, NUL; the descriptor given,
 * which stays the caller's; or, for standard error, where standard
 * output goes. fds[i] is -1 for a stream not a pipe.
 *
 * A batch file (.bat, .cmd) is refused, with ENOEXEC: cmd.exe would run
 * it, and cmd.exe reads its command line by rules no quoting of
 * arguments is safe under. Run cmd.exe itself, with /c, to say that
 * this is what is meant. */
int dx_rt_spawn(dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, const int streams[3], int *pid, int fds[3]) {
	dx_string *items = args->items;
	int e = 0;
	wchar_t *wcmd = NULL, *prog = NULL, *wline = NULL, *wdir = NULL, *block = NULL;
	/* mine[i] is the parent's end of stream i's pipe; child[i] the
	 * handle the child is given, closed here once it holds its own. */
	HANDLE mine[3] = { NULL, NULL, NULL }, child[3] = { NULL, NULL, NULL };
	dx_wt_buf line = { NULL, 0, 0, false };
	for (int i = 0; i < 3; i++) fds[i] = -1;
	/* No argument, name, directory or entry of the environment can
	 * carry a NUL: the system would end the string there. */
	if (dx_w_has_nul(cmd) || dx_w_has_nul(dir)) return EINVAL;
	for (dx_size i = 0; i < args->len; i++)
		if (dx_w_has_nul(items[i])) return EINVAL;
	for (dx_size i = 0; i < env->len; i++)
		if (dx_w_has_nul(((dx_string *)env->items)[i])) return EINVAL;
	if (!dx_wt_quote_program(&line, dx_str_data(cmd), cmd.len)) return EINVAL;
	for (dx_size i = 0; i < args->len; i++) {
		dx_wt_putc(&line, ' ');
		dx_wt_quote_arg(&line, dx_str_data(items[i]), items[i].len);
	}
	if (line.bad) {
		e = ENOMEM;
		goto done;
	}
	/* The system's limit on a command line, its terminator included. */
	if (line.len >= 32767) {
		e = E2BIG;
		goto done;
	}
	if ((wline = dx_w_wide(line.p, line.len)) == NULL || (wcmd = dx_w_wide(dx_str_data(cmd), cmd.len)) == NULL) {
		e = errno;
		goto done;
	}
	if (dir.len > 0) {
		char *cdir = dx_cstr(dir);
		wdir = dx_w_path(cdir);
		e = errno;
		free(cdir);
		if (wdir == NULL) goto done;
		e = 0;
	}
	if (env->len > 0 && (block = dx_w_env_block(env)) == NULL) {
		e = ENOMEM;
		goto done;
	}
	prog = dx_w_find_program(wcmd);
	if (prog == NULL) {
		e = ENOENT;
		goto done;
	}
	if (dx_w_ends_with(prog, L".bat") || dx_w_ends_with(prog, L".cmd")) {
		e = ENOEXEC;
		goto done;
	}
	pthread_mutex_lock(&dx_w_spawn_mu);
	SECURITY_ATTRIBUTES sa = { sizeof sa, NULL, TRUE };
	static const DWORD std_ids[3] = { STD_INPUT_HANDLE, STD_OUTPUT_HANDLE, STD_ERROR_HANDLE };
	for (int i = 0; i < 3 && e == 0; i++) {
		int s = streams[i];
		if (s == DX_STREAM_PIPE) {
			HANDLE r, w;
			if (!CreatePipe(&r, &w, &sa, 65536)) {
				e = dx_w_errno(GetLastError());
				break;
			}
			mine[i] = i == 0 ? w : r;
			child[i] = i == 0 ? r : w;
			/* The parent's end stays here. */
			SetHandleInformation(mine[i], HANDLE_FLAG_INHERIT, 0);
		} else if (s == DX_STREAM_NULL) {
			child[i] = CreateFileW(L"NUL", GENERIC_READ | GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE, &sa, OPEN_EXISTING, 0, NULL);
			if (child[i] == INVALID_HANDLE_VALUE) {
				child[i] = NULL;
				e = dx_w_errno(GetLastError());
			}
		} else if (s == DX_STREAM_STDOUT && i == 2) {
			/* The same handle as standard output, filled in below. */
		} else if (s >= 0) {
			if ((child[i] = dx_w_inheritable_fd(s)) == NULL) e = errno;
		} else {
			child[i] = dx_w_inheritable_std(std_ids[i]);
		}
	}
	if (e == 0) {
		bool err_is_out = streams[2] == DX_STREAM_STDOUT;
		/* The child is given these handles and no other, though this
		 * process may hold more that could be inherited: its own
		 * standard streams usually can, and a child that kept them
		 * would hold this program's output open after it ended. A
		 * handle is listed once. */
		HANDLE give[3];
		int ngive = 0;
		for (int i = 0; i < 3; i++)
			if (child[i] != NULL) give[ngive++] = child[i];
		STARTUPINFOEXW si;
		PROCESS_INFORMATION pi;
		memset(&si, 0, sizeof si);
		si.StartupInfo.cb = sizeof si;
		si.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
		si.StartupInfo.hStdInput = child[0];
		si.StartupInfo.hStdOutput = child[1];
		si.StartupInfo.hStdError = err_is_out ? child[1] : child[2];
		SIZE_T asize = 0;
		InitializeProcThreadAttributeList(NULL, 1, 0, &asize);
		si.lpAttributeList = malloc(asize);
		BOOL listed = si.lpAttributeList != NULL && InitializeProcThreadAttributeList(si.lpAttributeList, 1, 0, &asize);
		BOOL started = listed && (ngive == 0 || UpdateProcThreadAttribute(si.lpAttributeList, 0, PROC_THREAD_ATTRIBUTE_HANDLE_LIST, give, (SIZE_T)ngive * sizeof(HANDLE), NULL, NULL)) &&
			CreateProcessW(prog, wline, NULL, NULL, ngive > 0, CREATE_UNICODE_ENVIRONMENT | EXTENDED_STARTUPINFO_PRESENT, block, wdir, &si.StartupInfo, &pi);
		DWORD werr = GetLastError();
		if (listed) DeleteProcThreadAttributeList(si.lpAttributeList);
		free(si.lpAttributeList);
		if (!started) {
			/* A working directory that is not one. */
			e = werr == ERROR_DIRECTORY ? ENOENT : dx_w_errno(werr);
		} else {
			CloseHandle(pi.hThread);
			pthread_mutex_lock(&dx_w_kids.mu);
			if (dx_w_kids.n == dx_w_kids.cap) {
				int cap = dx_w_kids.cap ? dx_w_kids.cap * 2 : 8;
				void *v = realloc(dx_w_kids.v, (size_t)cap * sizeof *dx_w_kids.v);
				if (v != NULL) {
					dx_w_kids.v = v;
					dx_w_kids.cap = cap;
				}
			}
			if (dx_w_kids.n < dx_w_kids.cap) {
				dx_w_kids.v[dx_w_kids.n].pid = (int)pi.dwProcessId;
				dx_w_kids.v[dx_w_kids.n].h = pi.hProcess;
				dx_w_kids.n++;
			} else {
				CloseHandle(pi.hProcess);
			}
			pthread_mutex_unlock(&dx_w_kids.mu);
			*pid = (int)pi.dwProcessId;
		}
	}
	/* The child's handles, which it now holds for itself. */
	for (int i = 0; i < 3; i++)
		if (child[i] != NULL) CloseHandle(child[i]);
	pthread_mutex_unlock(&dx_w_spawn_mu);
	for (int i = 0; i < 3; i++) {
		if (mine[i] == NULL) continue;
		if (e != 0) {
			CloseHandle(mine[i]);
			continue;
		}
		int fd = dx_w_fd_handle(mine[i], DX_W_PIPE);
		if (fd < 0) dx_panic_cstr("out of memory");
		dx_w_fcntl(fd, F_SETFL, O_NONBLOCK);
		fds[i] = fd;
	}
done:
	free(line.p);
	free(wline);
	free(wcmd);
	free(wdir);
	free(block);
	free(prog);
	return e;
}

/* A pipe for two children to share, as `a | b` gives them: both ends
 * blocking, since the children are the ones who use them, and not
 * inheritable, so that only the child given an end holds a copy. */
int dx_rt_pipe(int fds[2]) {
	HANDLE r, w;
	if (!CreatePipe(&r, &w, NULL, 65536)) return dx_w_errno(GetLastError());
	fds[0] = dx_w_fd_handle(r, DX_W_PIPE);
	fds[1] = dx_w_fd_handle(w, DX_W_PIPE);
	if (fds[0] < 0 || fds[1] < 0) dx_panic_cstr("out of memory");
	return 0;
}

/* Takes the child's handle off the list, or returns NULL. */
static HANDLE dx_w_kid(int pid, bool take) {
	HANDLE h = NULL;
	pthread_mutex_lock(&dx_w_kids.mu);
	for (int i = 0; i < dx_w_kids.n; i++) {
		if (dx_w_kids.v[i].pid != pid) continue;
		h = dx_w_kids.v[i].h;
		if (take) dx_w_kids.v[i] = dx_w_kids.v[--dx_w_kids.n];
		break;
	}
	pthread_mutex_unlock(&dx_w_kids.mu);
	return h;
}

/* Reaps the child: its exit status. The wait polls with a backoff that
 * tops out at ten milliseconds, so it never holds a worker thread. */
int dx_rt_wait(int pid, dx_int *status) {
	HANDLE h = dx_w_kid(pid, false);
	if (h == NULL) return ECHILD;
	int64_t backoff = 100000;
	for (;;) {
		DWORD r = WaitForSingleObject(h, 0);
		if (r == WAIT_OBJECT_0) break;
		if (r != WAIT_TIMEOUT) return dx_w_errno(GetLastError());
		dx_sleep_ns(backoff);
		if (backoff < 10000000) backoff *= 2;
	}
	DWORD code = 0;
	if (!GetExitCodeProcess(h, &code)) return dx_w_errno(GetLastError());
	/* Two tasks waiting for one child: the first to get here has it. */
	if (dx_w_kid(pid, true) == NULL) return ECHILD;
	CloseHandle(h);
	*status = (dx_int)(int32_t)code;
	return 0;
}

/* Windows has no signals to send. Sent to another process, every
 * Signal ends it, which is what a program that handles none does with
 * them on POSIX, and its exit status is 128 plus the signal's number,
 * the status dx_rt_wait gives a child a signal ended. Signal 0 only
 * asks whether the process is there. */
static bool dx_w_signal_deliver(int signo);

static pthread_mutex_t dx_sig_mu = PTHREAD_MUTEX_INITIALIZER;
static struct { int signo; dx_chan *c; uint32_t tag; } dx_sig_subs[64];
static int dx_sig_n;
static bool dx_sig_installed;

int dx_rt_kill(int pid, int signo) {
	if ((DWORD)pid == GetCurrentProcessId()) {
		/* To itself a program sends what os.notify would hand it: the
		 * channels subscribed get it, and with none the process ends
		 * as a signal nobody handles ends one. Nothing is asked of the
		 * console, whose events go to every process attached to it. */
		if (signo == 0 || dx_w_signal_deliver(signo)) return 0;
		fflush(stdout);
		fflush(stderr);
		dx_w_console_restore();
		TerminateProcess(GetCurrentProcess(), (UINT)(128 + signo));
		return 0;
	}
	HANDLE h = dx_w_kid(pid, false);
	bool opened = false;
	if (h == NULL) {
		h = OpenProcess(PROCESS_TERMINATE | PROCESS_QUERY_LIMITED_INFORMATION, FALSE, (DWORD)pid);
		if (h == NULL) {
			DWORD err = GetLastError();
			return err == ERROR_INVALID_PARAMETER ? ESRCH : dx_w_errno(err);
		}
		opened = true;
	}
	int e = 0;
	DWORD code = 0;
	if (GetExitCodeProcess(h, &code) && code != STILL_ACTIVE) e = ESRCH;
	else if (signo != 0 && !TerminateProcess(h, (UINT)(128 + signo))) e = dx_w_errno(GetLastError());
	if (opened) CloseHandle(h);
	return e;
}

/* Signals: of those os.notify knows, the console's are the ones that
 * exist. Ctrl-C and Ctrl-Break arrive as Interrupt; the console being
 * closed, the user logging off and the system shutting down arrive as
 * Terminate, after which Windows ends the process within seconds
 * whatever it does. Hangup, User1 and User2 never arrive. Windows runs
 * the handler on a thread it makes for the purpose. */

/* Offers the signal to every channel subscribed to it; false when
 * there is none. */
static bool dx_w_signal_deliver(int signo) {
	bool taken = false;
	pthread_mutex_lock(&dx_sig_mu);
	for (int j = 0; j < dx_sig_n; j++) {
		if (dx_sig_subs[j].signo != signo) continue;
		uint32_t tag = dx_sig_subs[j].tag;
		dx_chan_try_send(dx_sig_subs[j].c, &tag);
		taken = true;
	}
	pthread_mutex_unlock(&dx_sig_mu);
	return taken;
}

static BOOL WINAPI dx_w_ctrl_handler(DWORD event) {
	int signo = event == CTRL_C_EVENT || event == CTRL_BREAK_EVENT ? SIGINT : SIGTERM;
	/* Not subscribed to: the default, which ends the process. */
	return dx_w_signal_deliver(signo) ? TRUE : FALSE;
}

void dx_rt_signal_notify(int signo, dx_chan *c, uint32_t tag) {
	atomic_store(&dx_signals_heard, 1);
	pthread_mutex_lock(&dx_sig_mu);
	if (dx_sig_n < 64) {
		dx_sig_subs[dx_sig_n].signo = signo;
		dx_sig_subs[dx_sig_n].c = dx_chan_copy(c);
		dx_sig_subs[dx_sig_n].tag = tag;
		dx_sig_n++;
	}
	if (!dx_sig_installed) {
		dx_sig_installed = true;
		SetConsoleCtrlHandler(dx_w_ctrl_handler, TRUE);
	}
	pthread_mutex_unlock(&dx_sig_mu);
}

/* ------------------------------------------------------------------ */
/* Profiling and the task dump                                         */

/* Not on Windows yet (the head of this file says why): asking for a
 * profile is answered with ENOSYS, and the environment variables that
 * ask for one with a line on standard error, so that nobody waits for
 * a file that will not come. */
int dx_memprof_on;

void dx_memprof_alloc(void *p, size_t n) {
	DX_UNUSED(p);
	DX_UNUSED(n);
}

void dx_memprof_free(void *p) { DX_UNUSED(p); }

void *dx_malloc_ext(size_t n) { return dx_malloc(n); }
/* The IR's allocation that cannot fail quietly (#1594): a closure's
 * environment. */
void *dx_xmalloc_ext(size_t n) { return dx_xmalloc(n); }
void dx_free_ext(void *p) { dx_free(p); }

static void dx_prof_init(void) {
	static const char *const vars[] = { "DEOX_CPUPROFILE", "DEOX_MEMPROFILE" };
	for (int i = 0; i < 2; i++) {
		const char *v = dx_w_getenv(vars[i]);
		if (v != NULL && v[0] != '\0') fprintf(stderr, "deox: %s is set, but profiling is not supported on Windows; no profile is written\n", vars[i]);
	}
}

static void dx_prof_thread_start(int kind, void *worker) {
	DX_UNUSED(kind);
	DX_UNUSED(worker);
}

static void dx_prof_poll_event(void) {}
static bool dx_dump_active(void) { return false; }
static void dx_prof_slab(char *base) { DX_UNUSED(base); }
static void dx_prof_flush(void) {}

int dx_prof_cpu_start(const char *path, size_t len) {
	DX_UNUSED(path);
	DX_UNUSED(len);
	return ENOSYS;
}

int dx_prof_cpu_stop(void) { return ENOSYS; }
static bool dx_prof_cpu_running(void) { return false; }

int dx_prof_heap_write(const char *path, size_t len) {
	DX_UNUSED(path);
	DX_UNUSED(len);
	return ENOSYS;
}

void dx_dump_tasks(void) {
	fprintf(stderr, "deox: the task dump is not supported on Windows\n");
	fflush(stderr);
}

/* The CPU's features on arm64: one answer for AES, PMULL, SHA1 and
 * SHA2 together, and the newer ones for SHA3 and SHA512, numbered here
 * for the SDKs that do not name them. */
#if defined(__aarch64__)
static uint64_t dx_os_cpu_arm64(void) {
	uint64_t w = 0;
	if (IsProcessorFeaturePresent(30)) w |= DX_CPU_AES | DX_CPU_CLMUL | DX_CPU_SHA1 | DX_CPU_SHA2;
	if (IsProcessorFeaturePresent(64)) w |= DX_CPU_SHA3;
	if (IsProcessorFeaturePresent(65)) w |= DX_CPU_SHA512;
	return w;
}
#endif
