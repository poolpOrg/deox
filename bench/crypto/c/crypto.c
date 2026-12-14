/* OpenSSL's side of bench/crypto/deox/crypto.dx, over EVP: the same
 * inputs, keys and seeds, the same algorithms in the same order, the
 * same lines. An OpenSSL without GCM-SIV (before 3.2), or without
 * ML-KEM and ML-DSA (before 3.5), prints no lines for them, and the
 * harness compares the lines it prints. */
#include <openssl/core_names.h>
#include <openssl/err.h>
#include <openssl/evp.h>
#include <openssl/opensslv.h>
#include <openssl/params.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

/* 511 and 1400 bytes are not whole turns of the AES-GCM kernels, 32
 * blocks: their tails stay measured (#1248). */
static const size_t sizes[] = {64, 511, 1024, 1400, 16384, 1048576};
#define NSIZES (int)(sizeof sizes / sizeof sizes[0])

/* The bulk algorithms: a digest, or an AEAD's seal. */
static const struct {
	const char *name, *evp;
	int key_len, aead;
} bulk[] = {
	{"sha256", "SHA256", 0, 0},
	{"aes128gcm", "AES-128-GCM", 16, 1},
	{"aes256gcm", "AES-256-GCM", 32, 1},
	{"aes128gcmsiv", "AES-128-GCM-SIV", 16, 1},
	{"aes256gcmsiv", "AES-256-GCM-SIV", 32, 1},
	{"chacha20poly1305", "ChaCha20-Poly1305", 32, 1},
	{"sha512", "SHA512", 0, 0},
	{"blake2b512", "BLAKE2B-512", 0, 0},
	{"blake2s256", "BLAKE2S-256", 0, 0},
};
#define NBULK (int)(sizeof bulk / sizeof bulk[0])

static const char *ops[] = {"x25519", "ed25519sign", "ed25519verify",
	"mlkem768keygen", "mlkem768encaps", "mlkem768decaps",
	"mldsa65keygen", "mldsa65sign", "mldsa65verify"};
#define NOPS (int)(sizeof ops / sizeof ops[0])

static EVP_MD *sha256;
static EVP_MD *md[NBULK];
static EVP_CIPHER_CTX *ctx[NBULK];
static unsigned char nonce[12], msg[64];

/* The keys of the operations, as crypto.dx makes them. */
static EVP_PKEY_CTX *xderive;
static EVP_PKEY *ed, *kem, *dsa;
static unsigned char edsig[64], ct[1088], dsig[3309];
static size_t dsig_len;
static EVP_SIGNATURE *mldsa;

static void die(const char *what)
{
	fprintf(stderr, "%s failed\n", what);
	ERR_print_errors_fp(stderr);
	exit(1);
}

static void bytes(unsigned char *p, size_t n, size_t mul, size_t add)
{
	for (size_t i = 0; i < n; i++)
		p[i] = (unsigned char)(i * mul + add);
}

static int64_t now(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

/* One run of bulk algorithm a over data into out: the digest, or the
 * ciphertext followed by the tag. Returns the length of out. */
static size_t once(int a, const unsigned char *data, size_t n, unsigned char *out)
{
	if (!bulk[a].aead) {
		unsigned int len;
		if (!EVP_Digest(data, n, out, &len, md[a], NULL))
			die("EVP_Digest");
		return len;
	}
	EVP_CIPHER_CTX *c = ctx[a];
	int len, fin;
	if (!EVP_EncryptInit_ex(c, NULL, NULL, NULL, nonce) ||
	    !EVP_EncryptUpdate(c, out, &len, data, (int)n) ||
	    !EVP_EncryptFinal_ex(c, out + len, &fin) ||
	    !EVP_CIPHER_CTX_ctrl(c, EVP_CTRL_AEAD_GET_TAG, 16, out + len + fin))
		die("seal");
	return (size_t)len + (size_t)fin + 16;
}

/* ML-KEM, ML-DSA and the calls that sign a message whole came with
 * OpenSSL 3.5: before it, from_seed makes no key and the operations
 * print no lines. */
#if OPENSSL_VERSION_NUMBER >= 0x30500000L
#define HAVE_PQ 1
#else
#define HAVE_PQ 0
#endif

/* A key of the named algorithm from a seed, as std/crypto's
 * decapsulation_key768 and private_key65 make one. */
static EVP_PKEY *from_seed(const char *alg, unsigned char *seed, size_t n)
{
#if HAVE_PQ
	EVP_PKEY_CTX *c = EVP_PKEY_CTX_new_from_name(NULL, alg, NULL);
	EVP_PKEY *k = NULL;
	OSSL_PARAM p[] = {OSSL_PARAM_construct_octet_string(OSSL_PKEY_PARAM_ML_KEM_SEED, seed, n), OSSL_PARAM_END};
	if (c == NULL || EVP_PKEY_fromdata_init(c) <= 0 || EVP_PKEY_fromdata(c, &k, EVP_PKEY_KEYPAIR, p) <= 0)
		return NULL;
	EVP_PKEY_CTX_free(c);
	return k;
#else
	(void)alg, (void)seed, (void)n;
	return NULL;
#endif
}

static EVP_PKEY *generate(const char *alg)
{
	EVP_PKEY *k = EVP_PKEY_Q_keygen(NULL, NULL, alg);
	if (k == NULL)
		die("keygen");
	return k;
}

static size_t ed_sign(unsigned char *out)
{
	EVP_MD_CTX *c = EVP_MD_CTX_new();
	size_t len = 64;
	if (c == NULL || !EVP_DigestSignInit(c, NULL, NULL, NULL, ed) ||
	    !EVP_DigestSign(c, out, &len, msg, sizeof msg))
		die("Ed25519 sign");
	EVP_MD_CTX_free(c);
	return len;
}

/* An ML-DSA-65 signature of msg, with an empty context: hedged, or
 * deterministic as std/crypto's sign_deterministic. */
static size_t dsa_sign(unsigned char *out, int deterministic)
{
#if !HAVE_PQ
	(void)out, (void)deterministic;
	die("ML-DSA sign");
	return 0;
#else
	EVP_PKEY_CTX *c = EVP_PKEY_CTX_new_from_pkey(NULL, dsa, NULL);
	OSSL_PARAM p[] = {OSSL_PARAM_construct_int(OSSL_SIGNATURE_PARAM_DETERMINISTIC, &deterministic), OSSL_PARAM_END};
	size_t len = sizeof dsig;
	if (c == NULL || EVP_PKEY_sign_message_init(c, mldsa, p) <= 0 ||
	    EVP_PKEY_sign(c, out, &len, msg, sizeof msg) <= 0)
		die("ML-DSA sign");
	EVP_PKEY_CTX_free(c);
	return len;
#endif
}

static int verify(EVP_PKEY *k, const unsigned char *sig, size_t n)
{
	int ok;
	if (k == ed) {
		EVP_MD_CTX *c = EVP_MD_CTX_new();
		if (c == NULL || !EVP_DigestVerifyInit(c, NULL, NULL, NULL, k))
			die("Ed25519 verify");
		ok = EVP_DigestVerify(c, sig, n, msg, sizeof msg) == 1;
		EVP_MD_CTX_free(c);
		return ok;
	}
#if HAVE_PQ
	EVP_PKEY_CTX *c = EVP_PKEY_CTX_new_from_pkey(NULL, k, NULL);
	if (c == NULL || EVP_PKEY_verify_message_init(c, mldsa, NULL) <= 0)
		die("ML-DSA verify");
	ok = EVP_PKEY_verify(c, sig, n, msg, sizeof msg) == 1;
	EVP_PKEY_CTX_free(c);
	return ok;
#else
	(void)ok;
	die("ML-DSA verify");
	return 0;
#endif
}

static size_t public_key(EVP_PKEY *k, unsigned char *out, size_t max)
{
	size_t len = max;
	if (!EVP_PKEY_get_octet_string_param(k, OSSL_PKEY_PARAM_PUB_KEY, out, max, &len))
		die("public key");
	return len;
}

/* One operation into out, as crypto.dx's op: check says to print what
 * comes of the fixed seeds rather than of fresh randomness. */
static size_t op(int o, unsigned char *out, size_t max, int check)
{
	size_t len = max, ctlen;
	EVP_PKEY_CTX *c;
	EVP_PKEY *k;
	switch (o) {
	case 0:
		if (EVP_PKEY_derive(xderive, out, &len) <= 0)
			die("X25519");
		return len;
	case 1:
		return ed_sign(out);
	case 2:
		out[0] = (unsigned char)verify(ed, edsig, sizeof edsig);
		return 1;
	case 3:
		if (check)
			return public_key(kem, out, max);
		k = generate("ML-KEM-768");
		len = public_key(k, out, max);
		EVP_PKEY_free(k);
		return len;
	case 4: {
		unsigned char secret[32];
		size_t slen = sizeof secret;
		ctlen = max;
		c = EVP_PKEY_CTX_new_from_pkey(NULL, kem, NULL);
		if (c == NULL || EVP_PKEY_encapsulate_init(c, NULL) <= 0 ||
		    EVP_PKEY_encapsulate(c, out, &ctlen, secret, &slen) <= 0)
			die("ML-KEM encapsulate");
		EVP_PKEY_CTX_free(c);
		if (check)
			return (size_t)sprintf((char *)out, "%zu %zu", slen, ctlen);
		return ctlen;
	}
	case 5:
		c = EVP_PKEY_CTX_new_from_pkey(NULL, kem, NULL);
		if (c == NULL || EVP_PKEY_decapsulate_init(c, NULL) <= 0 ||
		    EVP_PKEY_decapsulate(c, out, &len, ct, sizeof ct) <= 0)
			die("ML-KEM decapsulate");
		EVP_PKEY_CTX_free(c);
		return len;
	case 6:
		if (check)
			return public_key(dsa, out, max);
		k = generate("ML-DSA-65");
		len = public_key(k, out, max);
		EVP_PKEY_free(k);
		return len;
	case 7:
		if (check) {
			memcpy(out, dsig, dsig_len);
			return dsig_len;
		}
		return dsa_sign(out, 0);
	default:
		out[0] = (unsigned char)verify(dsa, dsig, dsig_len);
		return 1;
	}
}

static void setup_ops(void)
{
	unsigned char b[64];
	bytes(msg, sizeof msg, 3, 5);
	bytes(b, 32, 3, 1);
	EVP_PKEY *xs = EVP_PKEY_new_raw_private_key(EVP_PKEY_X25519, NULL, b, 32);
	bytes(b, 32, 7, 2);
	EVP_PKEY *xp = EVP_PKEY_new_raw_private_key(EVP_PKEY_X25519, NULL, b, 32);
	xderive = EVP_PKEY_CTX_new(xs, NULL);
	if (xs == NULL || xp == NULL || xderive == NULL ||
	    EVP_PKEY_derive_init(xderive) <= 0 || EVP_PKEY_derive_set_peer(xderive, xp) <= 0)
		die("X25519 setup");
	bytes(b, 32, 5, 9);
	ed = EVP_PKEY_new_raw_private_key(EVP_PKEY_ED25519, NULL, b, 32);
	if (ed == NULL)
		die("Ed25519 setup");
	ed_sign(edsig);
	bytes(b, 64, 11, 3);
	kem = from_seed("ML-KEM-768", b, 64);
	bytes(ct, sizeof ct, 17, 4);
	bytes(b, 32, 13, 7);
	dsa = from_seed("ML-DSA-65", b, 32);
	mldsa = EVP_SIGNATURE_fetch(NULL, "ML-DSA-65", NULL);
	if (dsa != NULL && mldsa != NULL)
		dsig_len = dsa_sign(dsig, 1);
	ERR_clear_error();
}

static void report(const char *name, size_t n, const unsigned char *out, size_t len)
{
	unsigned char d[32];
	unsigned int dl;
	if (!EVP_Digest(out, len, d, &dl, sha256, NULL))
		die("EVP_Digest");
	printf("%s %zu ", name, n);
	for (int i = 0; i < 32; i++)
		printf("%02x", d[i]);
	printf("\n");
}

int main(int argc, char **argv)
{
	const char *mode = argc > 1 ? argv[1] : "check";
	int check = strcmp(mode, "check") == 0;
	int64_t budget = (argc > 2 ? atoll(argv[2]) : 250) * 1000000;
	/* bench MS NAME times only NAME, for a profiler. */
	const char *only = argc > 3 ? argv[3] : NULL;
	unsigned char key[32];
	bytes(key, sizeof key, 1, 0);
	bytes(nonce, sizeof nonce, 1, 128);
	sha256 = EVP_MD_fetch(NULL, "SHA256", NULL);
	if (sha256 == NULL)
		die("EVP_MD_fetch");
	for (int a = 0; a < NBULK; a++) {
		if (!bulk[a].aead) {
			md[a] = EVP_MD_fetch(NULL, bulk[a].evp, NULL);
			if (md[a] == NULL)
				die("EVP_MD_fetch");
			continue;
		}
		EVP_CIPHER *cipher = EVP_CIPHER_fetch(NULL, bulk[a].evp, NULL);
		if (cipher == NULL) {
			ERR_clear_error();
			continue;
		}
		ctx[a] = EVP_CIPHER_CTX_new();
		if (ctx[a] == NULL || !EVP_EncryptInit_ex(ctx[a], cipher, NULL, key, NULL))
			die("EVP_EncryptInit_ex");
	}
	setup_ops();
	size_t max = sizes[NSIZES - 1];
	unsigned char *data = malloc(max), *out = malloc(max + 16);
	if (data == NULL || out == NULL)
		die("malloc");
	for (int a = 0; a < NBULK; a++) {
		if ((bulk[a].aead && ctx[a] == NULL) || (only && strcmp(only, bulk[a].name) != 0))
			continue;
		for (int s = 0; s < NSIZES; s++) {
			size_t n = sizes[s];
			bytes(data, n, 7, 1);
			size_t len = once(a, data, n, out);
			if (check) {
				report(bulk[a].name, n, out, len);
				continue;
			}
			int64_t iters = 0, t0 = now();
			while (now() - t0 < budget) {
				once(a, data, n, out);
				iters++;
			}
			int64_t ns = now() - t0;
			printf("%s %zu %lld\n", bulk[a].name, n, (long long)((double)(iters * (int64_t)n) * 1e9 / (double)ns));
		}
	}
	for (int o = 0; o < NOPS; o++) {
		if ((o >= 3 && o <= 5 && kem == NULL) || (only && strcmp(only, ops[o]) != 0))
			continue;
		if (o >= 6 && (dsa == NULL || mldsa == NULL))
			continue;
		if (check) {
			size_t len = op(o, out, max, 1);
			report(ops[o], 0, out, len);
			continue;
		}
		int64_t iters = 0, t0 = now();
		while (now() - t0 < budget) {
			op(o, out, max, 0);
			iters++;
		}
		int64_t ns = now() - t0;
		printf("%s 0 %lld\n", ops[o], (long long)((double)iters * 1e9 / (double)ns));
	}
	return 0;
}
