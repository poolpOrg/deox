/*
 * The numerics benchmark in plain C (docs/numerics.md, step 4): the
 * cases of bench/numerics/deox/numerics.dx on the same inputs.
 *
 *   numerics check plain|blas      the results
 *   numerics bench plain|blas MS   each case's seconds an operation
 *
 * plain is C's own loops: gemm and gemv as written, solve by LU with
 * partial pivoting, and std/ode's Dormand-Prince, Radau IIA and RK4
 * transliterated line for line; it has no eigh. blas is CBLAS's gemm
 * and gemv and LAPACK's dgesv and dsyev, and no ODE. Build with
 * cc -O2 numerics.c -lopenblas -lm (or the BLAS and LAPACK at hand).
 */
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

/* CBLAS and LAPACK, declared rather than included, so that the program
 * builds against any library that has the symbols. */
void cblas_dgemm(int, int, int, int, int, int, double, const double *, int, const double *, int, double, double *, int);
void cblas_dgemv(int, int, int, int, double, const double *, int, const double *, int, double, double *, int);
void dgesv_(const int *, const int *, double *, const int *, int *, double *, const int *, int *);
void dsyev_(const char *, const char *, const int *, double *, const int *, double *, double *, const int *, int *, size_t, size_t);

static int blas;

static double entry(size_t i, size_t j) { return (double)((i * 37 + j * 11 + 5) % 101) / 101.0 - 0.5; }

static double *matrix(size_t n, const char *kind) {
	double *a = malloc(n * n * sizeof *a);
	for (size_t i = 0; i < n; i++)
		for (size_t j = 0; j < n; j++) {
			double v = !strcmp(kind, "sym") ? entry(i, j) + entry(j, i) : !strcmp(kind, "t") ? entry(j, i) : entry(i, j);
			if (!strcmp(kind, "dom") && i == j) v += (double)n;
			a[i * n + j] = v;
		}
	return a;
}

static double now(void) {
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return ts.tv_sec + ts.tv_nsec / 1e9;
}

typedef struct { double out[4]; int nout; long steps, evals; } run_t;

static run_t three(double a, double b, double c) { run_t r = {{a, b, c}, 3, 0, 0}; return r; }

static double sum(const double *x, size_t n) { double s = 0; for (size_t i = 0; i < n; i++) s += x[i]; return s; }

/* A linear algebra case's inputs, built before its clock starts; the
 * operation copies what it overwrites, as std/linalg and NumPy do. */
static double *in_a, *in_b;

static void inputs(const char *name, size_t n) {
	free(in_a), free(in_b);
	in_a = in_b = NULL;
	if (!strcmp(name, "gemm")) in_a = matrix(n, ""), in_b = matrix(n, "t");
	if (!strcmp(name, "gemv")) {
		in_a = matrix(n, ""), in_b = malloc(n * sizeof *in_b);
		for (size_t i = 0; i < n; i++) in_b[i] = entry(i, 3);
	}
	if (!strcmp(name, "solve")) {
		in_a = matrix(n, "dom"), in_b = malloc(n * sizeof *in_b);
		for (size_t i = 0; i < n; i++) in_b[i] = 1.0;
	}
	if (!strcmp(name, "eigh")) in_a = matrix(n, "sym");
}

static double *copy(const double *x, size_t n) {
	double *y = malloc(n * sizeof *y);
	memcpy(y, x, n * sizeof *y);
	return y;
}

static run_t gemm(size_t n) {
	const double *a = in_a, *b = in_b;
	double *c = calloc(n * n, sizeof *c);
	if (blas) {
		cblas_dgemm(101, 111, 111, n, n, n, 1.0, a, n, b, n, 0.0, c, n);
	} else {
		for (size_t i = 0; i < n; i++)
			for (size_t p = 0; p < n; p++) {
				double x = a[i * n + p];
				for (size_t j = 0; j < n; j++) c[i * n + j] += x * b[p * n + j];
			}
	}
	run_t r = three(sum(c, n * n), c[0], c[n * n - 1]);
	free(c);
	return r;
}

static run_t gemv(size_t n) {
	const double *a = in_a, *x = in_b;
	double *y = calloc(n, sizeof *y);
	if (blas) {
		cblas_dgemv(101, 111, n, n, 1.0, a, n, x, 1, 0.0, y, 1);
	} else {
		for (size_t i = 0; i < n; i++) {
			double s = 0;
			for (size_t j = 0; j < n; j++) s += a[i * n + j] * x[j];
			y[i] = s;
		}
	}
	run_t r = three(sum(y, n), y[0], y[n - 1]);
	free(y);
	return r;
}

/* LU with partial pivoting, row-major, as std/linalg's lu_in. */
static void lu_in(double *a, size_t *piv, size_t n) {
	for (size_t k = 0; k < n; k++) {
		size_t p = k;
		double best = fabs(a[k * n + k]);
		for (size_t i = k + 1; i < n; i++)
			if (fabs(a[i * n + k]) > best) best = fabs(a[i * n + k]), p = i;
		piv[k] = p;
		if (p != k)
			for (size_t j = 0; j < n; j++) { double x = a[k * n + j]; a[k * n + j] = a[p * n + j]; a[p * n + j] = x; }
		double d = a[k * n + k];
		if (d == 0) continue;
		for (size_t i = k + 1; i < n; i++) {
			double l = a[i * n + k] / d;
			a[i * n + k] = l;
			if (l != 0)
				for (size_t j = k + 1; j < n; j++) a[i * n + j] -= l * a[k * n + j];
		}
	}
}

static void lu_solve_in(const double *a, const size_t *piv, size_t n, double *b) {
	for (size_t k = 0; k < n; k++)
		if (piv[k] != k) { double x = b[k]; b[k] = b[piv[k]]; b[piv[k]] = x; }
	for (size_t i = 0; i < n; i++) {
		double s = b[i];
		for (size_t j = 0; j < i; j++) s -= a[i * n + j] * b[j];
		b[i] = s;
	}
	for (size_t i = n; i-- > 0;) {
		double s = b[i];
		for (size_t j = i + 1; j < n; j++) s -= a[i * n + j] * b[j];
		b[i] = s / a[i * n + i];
	}
}

static run_t solve(size_t n) {
	double *a = copy(in_a, n * n), *b = copy(in_b, n);
	if (blas) {
		/* Fortran reads the row-major a as its transpose: solve that
		 * one's transpose, which dgesv cannot, so transpose first. */
		double *t = malloc(n * n * sizeof *t);
		for (size_t i = 0; i < n; i++)
			for (size_t j = 0; j < n; j++) t[j * n + i] = a[i * n + j];
		int nn = n, one = 1, info, *ipiv = malloc(n * sizeof *ipiv);
		dgesv_(&nn, &one, t, &nn, ipiv, b, &nn, &info);
		free(t), free(ipiv);
	} else {
		size_t *piv = malloc(n * sizeof *piv);
		lu_in(a, piv, n);
		lu_solve_in(a, piv, n, b);
		free(piv);
	}
	run_t r = three(sum(b, n), b[0], b[n - 1]);
	free(a), free(b);
	return r;
}

static run_t eigh(size_t n) {
	double *a = copy(in_a, n * n), *w = malloc(n * sizeof *w), q;
	int nn = n, lwork = -1, info;
	dsyev_("V", "L", &nn, a, &nn, w, &q, &lwork, &info, 1, 1);
	lwork = (int)q;
	double *work = malloc(lwork * sizeof *work);
	dsyev_("V", "L", &nn, a, &nn, w, work, &lwork, &info, 1, 1);
	run_t r = three(sum(w, n), w[0], w[n - 1]);
	free(a), free(w), free(work);
	return r;
}

/* ---- The ODE problems ---- */

typedef void (*rhs_t)(double, const double *, double *);

static const double MU = 0.012277471;
static const double ARENSTORF_T = 17.0652165601579625588917206249;
static const double ARENSTORF_Y0[4] = {0.994, 0.0, 0.0, -2.00158510637908252240537862224};

static void arenstorf(double t, const double *y, double *dy) {
	double a = y[0] + MU, b = y[0] - 1.0 + MU;
	double d1 = pow(a * a + y[1] * y[1], 1.5), d2 = pow(b * b + y[1] * y[1], 1.5);
	dy[0] = y[2];
	dy[1] = y[3];
	dy[2] = y[0] + 2.0 * y[3] - (1.0 - MU) * a / d1 - MU * b / d2;
	dy[3] = y[1] - 2.0 * y[2] - (1.0 - MU) * y[1] / d1 - MU * y[1] / d2;
}

static void lorenz(double t, const double *y, double *dy) {
	dy[0] = 10.0 * (y[1] - y[0]);
	dy[1] = y[0] * (28.0 - y[2]) - y[1];
	dy[2] = y[0] * y[1] - 8.0 / 3.0 * y[2];
}

static void robertson(double t, const double *y, double *dy) {
	dy[0] = -0.04 * y[0] + 1e4 * y[1] * y[2];
	dy[1] = 0.04 * y[0] - 1e4 * y[1] * y[2] - 3e7 * y[1] * y[1];
	dy[2] = 3e7 * y[1] * y[1];
}

static void robertson_jac(double t, const double *y, double *j) {
	j[0] = -0.04, j[1] = 1e4 * y[2], j[2] = 1e4 * y[1];
	j[3] = 0.04, j[4] = -1e4 * y[2] - 6e7 * y[1], j[5] = -1e4 * y[1];
	j[6] = 0.0, j[7] = 6e7 * y[1], j[8] = 0.0;
}

static void vdp(double t, const double *y, double *dy) {
	dy[0] = y[1];
	dy[1] = 1000.0 * (1.0 - y[0] * y[0]) * y[1] - y[0];
}

static void vdp_jac(double t, const double *y, double *j) {
	j[0] = 0.0, j[1] = 1.0, j[2] = -2000.0 * y[0] * y[1] - 1.0, j[3] = 1000.0 * (1.0 - y[0] * y[0]);
}

/* ---- std/ode, transliterated ---- */

typedef struct {
	int n, radau;
	double t, t_bound, dir, h_abs, rtol, atol, max_step;
	double *y, *fy, *y_new, *tmp, *k, *y_old, *q, t_old;
	int stepped;
	long steps, evals;
	/* Radau */
	double *jac, *lu_re, *lu_c_re, *lu_c_im, *z, *w, *dw, *ff, *vre, *vim, *sc;
	size_t *piv_re, *piv_c;
	int current_jac, have_lu, have_h_old, have_err_old;
	double h_abs_old, err_old, newton_tol;
} core_t;

static double rms_scaled_first(core_t *c, rhs_t f, double order) {
	int n = c->n;
	double span = fabs(c->t_bound - c->t), d0 = 0, d1 = 0;
	if (span == 0) return 0;
	for (int i = 0; i < n; i++) {
		double sc = c->atol + fabs(c->y[i]) * c->rtol;
		d0 += (c->y[i] / sc) * (c->y[i] / sc);
		d1 += (c->fy[i] / sc) * (c->fy[i] / sc);
	}
	d0 = sqrt(d0 / n), d1 = sqrt(d1 / n);
	double h0 = (d0 < 1e-5 || d1 < 1e-5) ? 1e-6 : 0.01 * d0 / d1;
	if (h0 > span) h0 = span;
	double y1[8], f1[8];
	for (int i = 0; i < n; i++) y1[i] = c->y[i] + h0 * c->dir * c->fy[i];
	f(c->t + h0 * c->dir, y1, f1);
	c->evals++;
	double d2 = 0;
	for (int i = 0; i < n; i++) {
		double sc = c->atol + fabs(c->y[i]) * c->rtol, v = (f1[i] - c->fy[i]) / sc;
		d2 += v * v;
	}
	d2 = sqrt(d2 / n) / h0;
	double h1 = (d1 <= 1e-15 && d2 <= 1e-15) ? (h0 * 1e-3 > 1e-6 ? h0 * 1e-3 : 1e-6)
	                                         : pow(0.01 / (d1 > d2 ? d1 : d2), 1.0 / (order + 1.0));
	double h = 100.0 * h0;
	if (h1 < h) h = h1;
	if (span < h) h = span;
	if (c->max_step < h) h = c->max_step;
	return h;
}

static double spacing(double t, double dir) { return fabs(nextafter(t, dir * INFINITY) - t); }

static const double RK_C[6] = {0.0, 0.2, 0.3, 0.8, 8.0 / 9.0, 1.0};
static const double RK_A[15] = {0.2, 3.0 / 40.0, 9.0 / 40.0, 44.0 / 45.0, -56.0 / 15.0, 32.0 / 9.0,
	19372.0 / 6561.0, -25360.0 / 2187.0, 64448.0 / 6561.0, -212.0 / 729.0,
	9017.0 / 3168.0, -355.0 / 33.0, 46732.0 / 5247.0, 49.0 / 176.0, -5103.0 / 18656.0};
static const double RK_B[6] = {35.0 / 384.0, 0.0, 500.0 / 1113.0, 125.0 / 192.0, -2187.0 / 6784.0, 11.0 / 84.0};
static const double RK_E[7] = {-71.0 / 57600.0, 0.0, 71.0 / 16695.0, -71.0 / 1920.0, 17253.0 / 339200.0, -22.0 / 525.0, 1.0 / 40.0};

static void rk_try(core_t *c, rhs_t f, double h) {
	int n = c->n;
	memcpy(c->k, c->fy, n * sizeof(double));
	int a = 0;
	for (int s = 1; s < 6; s++) {
		for (int i = 0; i < n; i++) {
			double dy = 0;
			for (int j = 0; j < s; j++) dy += c->k[j * n + i] * RK_A[a + j];
			c->tmp[i] = c->y[i] + dy * h;
		}
		a += s;
		f(c->t + RK_C[s] * h, c->tmp, c->k + s * n);
	}
	for (int i = 0; i < n; i++) {
		double dy = 0;
		for (int j = 0; j < 6; j++) dy += c->k[j * n + i] * RK_B[j];
		c->y_new[i] = c->y[i] + h * dy;
	}
	f(c->t + h, c->y_new, c->k + 6 * n);
	c->evals += 6;
}

static int rk_step(core_t *c, rhs_t f) {
	int n = c->n;
	double min_step = 10.0 * spacing(c->t, c->dir), h_abs = c->h_abs, h, t_new;
	if (h_abs > c->max_step) h_abs = c->max_step; else if (h_abs < min_step) h_abs = min_step;
	int rejected = 0;
	for (;;) {
		if (h_abs < min_step) return -1;
		h = h_abs * c->dir;
		t_new = c->t + h;
		if (c->dir * (t_new - c->t_bound) > 0) t_new = c->t_bound;
		h = t_new - c->t;
		h_abs = fabs(h);
		rk_try(c, f, h);
		double s = 0;
		for (int i = 0; i < n; i++) {
			double e = 0;
			for (int j = 0; j < 7; j++) e += c->k[j * n + i] * RK_E[j];
			double yb = fabs(c->y[i]) > fabs(c->y_new[i]) ? fabs(c->y[i]) : fabs(c->y_new[i]);
			double v = e * h / (c->atol + yb * c->rtol);
			s += v * v;
		}
		double err = sqrt(s / n);
		if (err < 1.0) {
			double factor = err == 0 ? 10.0 : 0.9 * pow(err, -0.2);
			if (factor > 10.0) factor = 10.0;
			if (rejected && factor > 1.0) factor = 1.0;
			h_abs *= factor;
			break;
		}
		double factor = 0.9 * pow(err, -0.2);
		if (factor < 0.2) factor = 0.2;
		h_abs *= factor;
		rejected = 1;
	}
	c->t_old = c->t;
	memcpy(c->y_old, c->y, n * sizeof(double));
	memcpy(c->y, c->y_new, n * sizeof(double));
	memcpy(c->fy, c->k + 6 * n, n * sizeof(double));
	c->t = t_new;
	c->h_abs = h_abs;
	c->stepped = 1;
	c->steps++;
	return 0;
}

#define S6 2.449489742783178
static const double RD_C[3] = {(4.0 - S6) / 10.0, (4.0 + S6) / 10.0, 1.0};
static const double RD_E[3] = {(-13.0 - 7.0 * S6) / 3.0, (-13.0 + 7.0 * S6) / 3.0, -1.0 / 3.0};
static const double MU_RE = 3.637834252744496, MU_C_RE = 2.6810828736277523, MU_C_IM = -3.050430199247411;
static const double RD_T[9] = {0.09443876248897524, -0.14125529502095421, 0.03002919410514742,
	0.25021312296533332, 0.20412935229379994, -0.38294211275726192, 1.0, 1.0, 0.0};
static const double RD_TI[9] = {4.17871859155190428, 0.32768282076106237, 0.52337644549944951,
	-4.17871859155190428, -0.32768282076106237, 0.47662355450055044,
	0.50287263494578682, -2.57192694985560522, 0.59603920482822492};
static const double RD_P[9] = {13.0 / 3.0 + 7.0 * S6 / 3.0, -23.0 / 3.0 - 22.0 * S6 / 3.0, 10.0 / 3.0 + 5.0 * S6,
	13.0 / 3.0 - 7.0 * S6 / 3.0, -23.0 / 3.0 + 22.0 * S6 / 3.0, 10.0 / 3.0 - 5.0 * S6,
	1.0 / 3.0, -8.0 / 3.0, 10.0 / 3.0};

static void cdiv(double ar, double ai, double br, double bi, double *qr, double *qi) {
	if (fabs(br) >= fabs(bi)) {
		double r = bi / br, d = br + bi * r;
		*qr = (ar + ai * r) / d, *qi = (ai - ar * r) / d;
	} else {
		double r = br / bi, d = br * r + bi;
		*qr = (ar * r + ai) / d, *qi = (ai * r - ar) / d;
	}
}

static void clu_in(double *re, double *im, size_t *piv, size_t n) {
	for (size_t k = 0; k < n; k++) {
		size_t p = k;
		double best = fabs(re[k * n + k]) + fabs(im[k * n + k]);
		for (size_t i = k + 1; i < n; i++) {
			double v = fabs(re[i * n + k]) + fabs(im[i * n + k]);
			if (v > best) best = v, p = i;
		}
		piv[k] = p;
		if (p != k)
			for (size_t j = 0; j < n; j++) {
				double x = re[k * n + j]; re[k * n + j] = re[p * n + j]; re[p * n + j] = x;
				double y = im[k * n + j]; im[k * n + j] = im[p * n + j]; im[p * n + j] = y;
			}
		double dr = re[k * n + k], di = im[k * n + k];
		if (dr == 0 && di == 0) continue;
		for (size_t i = k + 1; i < n; i++) {
			double lr, li;
			cdiv(re[i * n + k], im[i * n + k], dr, di, &lr, &li);
			re[i * n + k] = lr, im[i * n + k] = li;
			if (lr != 0 || li != 0)
				for (size_t j = k + 1; j < n; j++) {
					double ur = re[k * n + j], ui = im[k * n + j];
					re[i * n + j] -= lr * ur - li * ui;
					im[i * n + j] -= lr * ui + li * ur;
				}
		}
	}
}

static void clu_solve_in(const double *re, const double *im, const size_t *piv, size_t n, double *br, double *bi) {
	for (size_t k = 0; k < n; k++)
		if (piv[k] != k) {
			double x = br[k]; br[k] = br[piv[k]]; br[piv[k]] = x;
			double y = bi[k]; bi[k] = bi[piv[k]]; bi[piv[k]] = y;
		}
	for (size_t i = 0; i < n; i++) {
		double sr = br[i], si = bi[i];
		for (size_t j = 0; j < i; j++) {
			double ar = re[i * n + j], ai = im[i * n + j];
			sr -= ar * br[j] - ai * bi[j];
			si -= ar * bi[j] + ai * br[j];
		}
		br[i] = sr, bi[i] = si;
	}
	for (size_t i = n; i-- > 0;) {
		double sr = br[i], si = bi[i];
		for (size_t j = i + 1; j < n; j++) {
			double ar = re[i * n + j], ai = im[i * n + j];
			sr -= ar * br[j] - ai * bi[j];
			si -= ar * bi[j] + ai * br[j];
		}
		cdiv(sr, si, re[i * n + i], im[i * n + i], &br[i], &bi[i]);
	}
}

static void radau_lu(core_t *c, double h) {
	int n = c->n;
	double mr = MU_RE / h, cr = MU_C_RE / h, ci = MU_C_IM / h;
	for (int i = 0; i < n; i++)
		for (int j = 0; j < n; j++) {
			double d = i == j ? 1.0 : 0.0;
			c->lu_re[i * n + j] = mr * d - c->jac[i * n + j];
			c->lu_c_re[i * n + j] = cr * d - c->jac[i * n + j];
			c->lu_c_im[i * n + j] = ci * d;
		}
	lu_in(c->lu_re, c->piv_re, n);
	clu_in(c->lu_c_re, c->lu_c_im, c->piv_c, n);
	c->have_lu = 1;
}

static int all_finite(const double *v, int n) {
	for (int i = 0; i < n; i++) if (!isfinite(v[i])) return 0;
	return 1;
}

static int collocation(core_t *c, rhs_t f, double h, int *n_iter, double *rate_out) {
	int n = c->n;
	double t = c->t, mr = MU_RE / h, cr = MU_C_RE / h, ci = MU_C_IM / h;
	for (int r = 0; r < 3; r++)
		for (int i = 0; i < n; i++) {
			double s = 0;
			for (int j = 0; j < 3; j++) s += RD_TI[r * 3 + j] * c->z[j * n + i];
			c->w[r * n + i] = s;
		}
	double old = 0, rate = NAN;
	int have_old = 0;
	for (int k = 0; k < 6; k++) {
		for (int s = 0; s < 3; s++) {
			for (int i = 0; i < n; i++) c->tmp[i] = c->y[i] + c->z[s * n + i];
			f(t + h * RD_C[s], c->tmp, c->ff + s * n);
		}
		c->evals += 3;
		*rate_out = rate;
		*n_iter = k + 1;
		if (!all_finite(c->ff, 3 * n)) return 0;
		for (int i = 0; i < n; i++) {
			double f0 = c->ff[i], f1 = c->ff[n + i], f2 = c->ff[2 * n + i];
			double w0 = c->w[i], w1 = c->w[n + i], w2 = c->w[2 * n + i];
			c->dw[i] = f0 * RD_TI[0] + f1 * RD_TI[1] + f2 * RD_TI[2] - mr * w0;
			c->vre[i] = f0 * RD_TI[3] + f1 * RD_TI[4] + f2 * RD_TI[5] - (cr * w1 - ci * w2);
			c->vim[i] = f0 * RD_TI[6] + f1 * RD_TI[7] + f2 * RD_TI[8] - (cr * w2 + ci * w1);
		}
		lu_solve_in(c->lu_re, c->piv_re, n, c->dw);
		clu_solve_in(c->lu_c_re, c->lu_c_im, c->piv_c, n, c->vre, c->vim);
		double s = 0;
		for (int i = 0; i < n; i++) {
			c->dw[n + i] = c->vre[i];
			c->dw[2 * n + i] = c->vim[i];
			for (int r = 0; r < 3; r++) { double v = c->dw[r * n + i] / c->sc[i]; s += v * v; }
		}
		double norm = sqrt(s / (3 * n));
		int have_rate = have_old;
		if (have_old) rate = norm / old;
		*rate_out = rate;
		if (have_rate && (rate >= 1.0 || pow(rate, 6 - k) / (1.0 - rate) * norm > c->newton_tol)) return 0;
		for (int v = 0; v < 3 * n; v++) c->w[v] += c->dw[v];
		for (int r = 0; r < 3; r++)
			for (int i = 0; i < n; i++) {
				double zz = 0;
				for (int j = 0; j < 3; j++) zz += RD_T[r * 3 + j] * c->w[j * n + i];
				c->z[r * n + i] = zz;
			}
		if (norm == 0 || (have_rate && rate / (1.0 - rate) * norm < c->newton_tol)) return 1;
		old = norm, have_old = 1;
	}
	*n_iter = 6;
	return 0;
}

static double predict_factor(double h_abs, double h_abs_old, int have_h_old, double err, double err_old, int have_err_old) {
	double mult = 1.0;
	if (have_err_old && have_h_old && err != 0) mult = h_abs / h_abs_old * pow(err_old / err, 0.25);
	if (mult > 1.0) mult = 1.0;
	return mult * pow(err, -0.25);
}

static void radau_error(core_t *c, double h, int corrected) {
	int n = c->n;
	for (int i = 0; i < n; i++) {
		double ze = (c->z[i] * RD_E[0] + c->z[n + i] * RD_E[1] + c->z[2 * n + i] * RD_E[2]) / h;
		c->vim[i] = (corrected ? c->vre[i] : c->fy[i]) + ze;
	}
	lu_solve_in(c->lu_re, c->piv_re, n, c->vim);
}

static double error_norm(core_t *c) {
	int n = c->n;
	double s = 0;
	for (int i = 0; i < n; i++) {
		double yb = fabs(c->y[i]) > fabs(c->y_new[i]) ? fabs(c->y[i]) : fabs(c->y_new[i]);
		double v = c->vim[i] / (c->atol + yb * c->rtol);
		s += v * v;
	}
	return sqrt(s / n);
}

static int radau_step(core_t *c, rhs_t f, rhs_t jac) {
	int n = c->n;
	double t = c->t, min_step = 10.0 * spacing(t, c->dir), h_abs = c->h_abs;
	int have_h_old = c->have_h_old, have_err_old = c->have_err_old;
	double h_abs_old = c->h_abs_old, err_old = c->err_old;
	if (c->h_abs > c->max_step || c->h_abs < min_step) {
		h_abs = c->h_abs > c->max_step ? c->max_step : min_step;
		have_h_old = have_err_old = 0;
	}
	int current_jac = c->current_jac, rejected = 0, n_iter = 0;
	double h = 0, t_new = 0, rate = 0, err = 0, safety = 0;
	for (;;) {
		if (h_abs < min_step) return -1;
		h = h_abs * c->dir;
		t_new = t + h;
		if (c->dir * (t_new - c->t_bound) > 0) t_new = c->t_bound;
		h = t_new - t;
		h_abs = fabs(h);
		for (int s = 0; s < 3; s++) {
			if (c->stepped) {
				double x = (t + h * RD_C[s] - c->t_old) / (c->t - c->t_old);
				for (int i = 0; i < n; i++) {
					int q = i * 3;
					double v = c->y_old[i] + c->q[q] * x + c->q[q + 1] * x * x + c->q[q + 2] * x * x * x;
					c->z[s * n + i] = v - c->y[i];
				}
			} else {
				for (int i = 0; i < n; i++) c->z[s * n + i] = 0;
			}
		}
		for (int i = 0; i < n; i++) c->sc[i] = c->atol + fabs(c->y[i]) * c->rtol;
		int converged = 0;
		for (;;) {
			if (!c->have_lu) radau_lu(c, h);
			converged = collocation(c, f, h, &n_iter, &rate);
			if (converged || current_jac) break;
			jac(c->t, c->y, c->jac);
			current_jac = 1;
			c->have_lu = 0;
		}
		if (!converged) { h_abs *= 0.5; c->have_lu = 0; continue; }
		for (int i = 0; i < n; i++) c->y_new[i] = c->y[i] + c->z[2 * n + i];
		radau_error(c, h, 0);
		err = error_norm(c);
		safety = 0.9 * 13.0 / (12.0 + n_iter);
		if (rejected && err > 1.0) {
			for (int i = 0; i < n; i++) c->tmp[i] = c->y[i] + c->vim[i];
			f(t, c->tmp, c->vre);
			c->evals++;
			radau_error(c, h, 1);
			err = error_norm(c);
		}
		if (err > 1.0) {
			double m = safety * predict_factor(h_abs, h_abs_old, have_h_old, err, err_old, have_err_old);
			h_abs *= m > 0.2 ? m : 0.2;
			c->have_lu = 0;
			rejected = 1;
			continue;
		}
		break;
	}
	int recompute_jac = n_iter > 2 && rate > 1e-3;
	double factor = safety * predict_factor(h_abs, h_abs_old, have_h_old, err, err_old, have_err_old);
	if (factor > 10.0) factor = 10.0;
	if (!recompute_jac && factor < 1.2) factor = 1.0; else c->have_lu = 0;
	for (int i = 0; i < n; i++)
		for (int m = 0; m < 3; m++)
			c->q[i * 3 + m] = c->z[i] * RD_P[m] + c->z[n + i] * RD_P[3 + m] + c->z[2 * n + i] * RD_P[6 + m];
	c->t_old = t;
	memcpy(c->y_old, c->y, n * sizeof(double));
	memcpy(c->y, c->y_new, n * sizeof(double));
	c->t = t_new;
	f(c->t, c->y, c->fy);
	c->evals++;
	if (recompute_jac) { jac(c->t, c->y, c->jac); current_jac = 1; } else current_jac = 0;
	c->h_abs_old = c->h_abs, c->have_h_old = 1;
	c->err_old = err, c->have_err_old = 1;
	c->h_abs = h_abs * factor;
	c->current_jac = current_jac;
	c->stepped = 1;
	c->steps++;
	return 0;
}

static run_t solve_ode(rhs_t f, rhs_t jac, int radau, double t1, const double *y0, int n, double rtol, double atol) {
	core_t c;
	memset(&c, 0, sizeof c);
	double *mem = calloc(64 * 8 + 16 * 8 * 8, sizeof(double));
	double *p = mem;
#define TAKE(name, len) (c.name = p, p += (len))
	TAKE(y, 8); TAKE(fy, 8); TAKE(y_new, 8); TAKE(tmp, 8); TAKE(k, 7 * 8); TAKE(y_old, 8); TAKE(q, 4 * 8);
	TAKE(jac, 64); TAKE(lu_re, 64); TAKE(lu_c_re, 64); TAKE(lu_c_im, 64); TAKE(z, 24); TAKE(w, 24); TAKE(dw, 24);
	TAKE(ff, 24); TAKE(vre, 8); TAKE(vim, 8); TAKE(sc, 8);
	size_t piv_re[8], piv_c[8];
	c.piv_re = piv_re, c.piv_c = piv_c;
	c.n = n, c.radau = radau, c.t = 0, c.t_bound = t1, c.dir = 1, c.rtol = rtol, c.atol = atol, c.max_step = INFINITY;
	memcpy(c.y, y0, n * sizeof(double));
	f(c.t, c.y, c.fy);
	c.evals++;
	c.h_abs = rms_scaled_first(&c, f, radau ? 3.0 : 4.0);
	if (radau) {
		double a = 10.0 * 2.220446049250313e-16 / rtol, r = sqrt(rtol), b = r < 0.03 ? r : 0.03;
		c.newton_tol = a > b ? a : b;
		jac(c.t, c.y, c.jac);
		c.current_jac = 1;
	}
	while (c.dir * (c.t - c.t_bound) < 0)
		if ((radau ? radau_step(&c, f, jac) : rk_step(&c, f)) != 0) { fprintf(stderr, "step too small\n"); exit(1); }
	run_t r = {{0}, n, c.steps, c.evals};
	memcpy(r.out, c.y, n * sizeof(double));
	free(mem);
	return r;
}

static run_t rk4(size_t steps) {
	double y[4], k1[4], k2[4], k3[4], k4[4], tmp[4], h = ARENSTORF_T / steps, t = 0;
	memcpy(y, ARENSTORF_Y0, sizeof y);
	for (size_t s = 0; s < steps; s++) {
		arenstorf(t, y, k1);
		for (int i = 0; i < 4; i++) tmp[i] = y[i] + 0.5 * h * k1[i];
		arenstorf(t + 0.5 * h, tmp, k2);
		for (int i = 0; i < 4; i++) tmp[i] = y[i] + 0.5 * h * k2[i];
		arenstorf(t + 0.5 * h, tmp, k3);
		for (int i = 0; i < 4; i++) tmp[i] = y[i] + h * k3[i];
		arenstorf(t + h, tmp, k4);
		for (int i = 0; i < 4; i++) y[i] = y[i] + h / 6.0 * (k1[i] + 2.0 * k2[i] + 2.0 * k3[i] + k4[i]);
		t = (s + 1) * h;
	}
	run_t r = {{y[0], y[1], y[2], y[3]}, 4, (long)steps, 4 * (long)steps};
	return r;
}

static run_t once(const char *name, size_t n) {
	static const double ones3[3] = {1, 1, 1}, rob0[3] = {1, 0, 0}, vdp0[2] = {2, 0};
	if (!strcmp(name, "gemm")) return gemm(n);
	if (!strcmp(name, "gemv")) return gemv(n);
	if (!strcmp(name, "solve")) return solve(n);
	if (!strcmp(name, "eigh")) return eigh(n);
	if (!strcmp(name, "arenstorf-6")) return solve_ode(arenstorf, NULL, 0, ARENSTORF_T, ARENSTORF_Y0, 4, 1e-6, 1e-9);
	if (!strcmp(name, "arenstorf-10")) return solve_ode(arenstorf, NULL, 0, ARENSTORF_T, ARENSTORF_Y0, 4, 1e-10, 1e-12);
	if (!strcmp(name, "lorenz")) return solve_ode(lorenz, NULL, 0, 20.0, ones3, 3, 1e-8, 1e-10);
	if (!strcmp(name, "robertson")) return solve_ode(robertson, robertson_jac, 1, 1e11, rob0, 3, 1e-6, 1e-10);
	if (!strcmp(name, "vdp")) return solve_ode(vdp, vdp_jac, 1, 3000.0, vdp0, 2, 1e-6, 1e-9);
	if (!strcmp(name, "rk4")) return rk4(n);
	fprintf(stderr, "no case %s\n", name);
	exit(2);
}

int main(int argc, char **argv) {
	const char *mode = argc > 1 ? argv[1] : "check";
	blas = argc > 2 && !strcmp(argv[2], "blas");
	double budget = argc > 3 ? atof(argv[3]) / 1000.0 : 0.3;
	static const struct { const char *name; size_t n; int linalg; } cases[] = {
		{"gemm", 64, 1}, {"gemm", 256, 1}, {"gemm", 1024, 1}, {"gemv", 1024, 1}, {"gemv", 4096, 1},
		{"solve", 256, 1}, {"solve", 1024, 1}, {"eigh", 128, 1}, {"eigh", 512, 1},
		{"arenstorf-6", 0, 0}, {"arenstorf-10", 0, 0}, {"lorenz", 0, 0}, {"robertson", 0, 0}, {"vdp", 0, 0}, {"rk4", 200000, 0},
	};
	for (size_t i = 0; i < sizeof cases / sizeof cases[0]; i++) {
		const char *name = cases[i].name;
		size_t n = cases[i].n;
		/* blas has the linear algebra; plain has the rest and no eigh. */
		if ((blas && !cases[i].linalg) || (!blas && !strcmp(name, "eigh"))) continue;
		inputs(name, n);
		if (!strcmp(mode, "check")) {
			run_t r = once(name, n);
			printf("%s %zu", name, n);
			for (int k = 0; k < r.nout; k++) printf(" %.17g", r.out[k]);
			printf(" %ld %ld\n", r.steps, r.evals);
			continue;
		}
		double best = INFINITY, start = now();
		run_t r;
		int iters = 0;
		while (iters == 0 || now() - start < budget) {
			double t0 = now();
			r = once(name, n);
			double dt = now() - t0;
			if (dt < best) best = dt;
			iters++;
		}
		printf("%s %zu %.6g %ld %ld\n", name, n, best, r.steps, r.evals);
	}
	return 0;
}
