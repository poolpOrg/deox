#include <stddef.h>
#include <stdint.h>
#define DEMO_VERSION 3
#define DEMO_NAME "demo"
typedef struct demo_ctx demo_ctx;
typedef enum { DEMO_OK = 0, DEMO_ERR = -1, DEMO_BIG = 1 << 4 } demo_status;
/* No negative values: clang makes it unsigned, as SDL_PixelFormat. */
typedef enum { DEMO_RGB = 0x16161804u, DEMO_ARGB = 0x16362004u, DEMO_NEXT } demo_format;
struct demo_point { int x, y; double weight; unsigned char tag[4]; };
typedef int (*demo_cb)(void *user, const char *msg);
demo_ctx *demo_open(const char *path, int flags);
void demo_close(demo_ctx *c);
demo_status demo_read(demo_ctx *c, void *buf, size_t n, size_t *got);
int demo_log(demo_ctx *c, const char *fmt, ...);
void demo_each(demo_ctx *c, demo_cb cb, void *user);
struct demo_point demo_center(const struct demo_point *pts, uint32_t n);
long demo_count(int type);
union demo_value { int i; double d; };
struct demo_flags { unsigned a : 1; unsigned b : 3; };
struct demo_holder { union demo_value v; int n; };
typedef unsigned long demo_size;
typedef demo_size demo_len;
demo_len demo_measure(const struct demo_holder *h, union demo_value *v, struct demo_flags *f);
static inline int demo_inline(int x) { return x + 1; }
long double demo_precise(void);
int demo_type_names(int type, int fn, char *_);
