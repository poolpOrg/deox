/* The 16-bit floats (docs/f16.md, step 4): _Float16 and __bf16 by
   value and in memory, ARM's __fp16 as storage, and a struct of them,
   which C passes in vector registers and is not bound by value. */
typedef _Float16 half_t;
struct half_pixel { _Float16 r, g; __bf16 w; __fp16 store[2]; };
half_t half_scale(half_t x, float k);
__bf16 half_mix(__bf16 a, _Float16 b);
void half_fill(struct half_pixel *p, __fp16 *out, int n);
struct half_pixel half_make(_Float16 r);
float half_sum(struct half_pixel p);
