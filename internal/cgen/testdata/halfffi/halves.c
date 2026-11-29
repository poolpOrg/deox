/* What main.dx calls: 16-bit floats by value, as _Float16 and __bf16,
 * both ways, past the argument registers, through a callback of the
 * program's, and into its @export functions (docs/f16.md, step 4). */
_Float16 Half_Scale(_Float16 x, float k) {
	return (_Float16)((float)x * k);
}

__bf16 Half_Mix(__bf16 a, _Float16 b, int n, double d) {
	return (__bf16)((float)a + (float)b * (float)n + (float)d);
}

/* Nine of each: more than amd64's and arm64's eight vector registers
 * for arguments, so the last go on the stack. */
float Half_Many(_Float16 a0, __bf16 b0, _Float16 a1, __bf16 b1, _Float16 a2, __bf16 b2, _Float16 a3, __bf16 b3,
		_Float16 a4, __bf16 b4, _Float16 a5, __bf16 b5, _Float16 a6, __bf16 b6, _Float16 a7, __bf16 b7,
		_Float16 a8, __bf16 b8) {
	return (float)a0 + (float)a1 * 2 + (float)a2 * 3 + (float)a3 * 4 + (float)a4 * 5 + (float)a5 * 6 + (float)a6 * 7 + (float)a7 * 8 + (float)a8 * 9 +
		(float)b0 * 100 + (float)b1 * 200 + (float)b8 * 900;
}

_Float16 Half_Apply(_Float16 (*f)(_Float16, __bf16), _Float16 x) {
	return f(x, (__bf16)0.5f);
}

_Float16 half_twice(_Float16 x);
__bf16 bf_neg(__bf16 x, float y);

float Half_CallExports(void) {
	return (float)half_twice((_Float16)1.25f) * 10 + (float)bf_neg((__bf16)3.0f, 0.5f);
}
