/* SIMD vectors, as graphene's types hold them (graphene_simd4f_t). */
typedef float v4f __attribute__((vector_size(16)));
typedef int v4i __attribute__((ext_vector_type(4)));

struct with_vec {
	v4f a;
	float b;
};

struct with_ivec {
	v4i lanes;
};

float vec_first(const struct with_vec *p);
v4f vec_add(v4f a, v4f b);
