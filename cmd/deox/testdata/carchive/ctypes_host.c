/* The host of TestCArchiveCTypes: reads each value testdata/carchive/
 * ctypes exports, under the C type its header names, and bumps the
 * counter both through the export and by itself. */
#include <stdio.h>

#include "libctypes.h"

int main(void) {
	printf("char=%d uchar=%u short=%d ushort=%u int=%d uint=%u\n", ct_char, ct_uchar, ct_short, ct_ushort, ct_int, ct_uint);
	printf("long=%ld ulong=%lu longlong=%lld ulonglong=%llu size=%zu ssize=%td time=%lld\n", ct_long, ct_ulong, ct_longlong, ct_ulonglong, ct_size, ct_ssize, (long long)ct_time);
	printf("float=%.2f double=%.2f\n", (double)ct_float, ct_double);
	int a = ct_bump();
	counter += 10;
	int b = ct_bump();
	printf("counter %d %d %d\n", a, b, counter);
	return 0;
}
