/* C library functions clang knows as builtins (#2276): clang 21 and
 * later give a builtin's redeclaration the builtin's own type, its
 * size_t spelled __size_t, which no header declares, and glibc 2.44
 * marks printf's format _Nonnull, which clang writes into the
 * parameter's type. Each must bind as the header declares it. */
#include <stddef.h>

size_t strlen(const char *s);
size_t strspn(const char *s, const char *accept);
int printf(const char *_Nonnull format, ...);
int snprintf(char *_Nullable s, size_t n, const char *_Nonnull format, ...);
