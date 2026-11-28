/* SHA-256 and AES-GCM seal over OpenSSL's EVP, the counterpart of
 * bench/crypto/deox/crypto.dx: the same inputs, the same two modes,
 * the same lines. */
#include <openssl/evp.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static const size_t sizes[] = {64, 1024, 16384, 1048576};
static const char *names[] = {"sha256", "aes128gcm", "aes256gcm"};

static EVP_MD *md;
static EVP_CIPHER_CTX *ctx[2];
static unsigned char nonce[12];

static void die(const char *what)
{
	fprintf(stderr, "%s failed\n", what);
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

/* One run of algorithm a over data into out: the digest, or the
 * ciphertext followed by the tag. Returns the length of out. */
static size_t once(int a, const unsigned char *data, size_t n, unsigned char *out)
{
	if (a == 0) {
		unsigned int len;
		if (!EVP_Digest(data, n, out, &len, md, NULL))
			die("EVP_Digest");
		return len;
	}
	EVP_CIPHER_CTX *c = ctx[a - 1];
	int len, fin;
	if (!EVP_EncryptInit_ex(c, NULL, NULL, NULL, nonce) ||
	    !EVP_EncryptUpdate(c, out, &len, data, (int)n) ||
	    !EVP_EncryptFinal_ex(c, out + len, &fin) ||
	    !EVP_CIPHER_CTX_ctrl(c, EVP_CTRL_GCM_GET_TAG, 16, out + len + fin))
		die("seal");
	return (size_t)len + (size_t)fin + 16;
}

int main(int argc, char **argv)
{
	const char *mode = argc > 1 ? argv[1] : "check";
	int64_t budget = (argc > 2 ? atoll(argv[2]) : 250) * 1000000;
	unsigned char key[32];
	bytes(key, sizeof key, 1, 0);
	bytes(nonce, sizeof nonce, 1, 128);
	md = EVP_MD_fetch(NULL, "SHA256", NULL);
	if (md == NULL)
		die("EVP_MD_fetch");
	for (int i = 0; i < 2; i++) {
		ctx[i] = EVP_CIPHER_CTX_new();
		if (ctx[i] == NULL ||
		    !EVP_EncryptInit_ex(ctx[i], i == 0 ? EVP_aes_128_gcm() : EVP_aes_256_gcm(), NULL, key, NULL))
			die("EVP_EncryptInit_ex");
	}
	size_t max = sizes[sizeof sizes / sizeof sizes[0] - 1];
	unsigned char *data = malloc(max), *out = malloc(max + 16);
	if (data == NULL || out == NULL)
		die("malloc");
	for (int a = 0; a < 3; a++) {
		for (size_t s = 0; s < sizeof sizes / sizeof sizes[0]; s++) {
			size_t n = sizes[s];
			bytes(data, n, 7, 1);
			size_t len = once(a, data, n, out);
			if (strcmp(mode, "check") == 0) {
				unsigned char d[32];
				unsigned int dl;
				if (a != 0) {
					if (!EVP_Digest(out, len, d, &dl, md, NULL))
						die("EVP_Digest");
				} else {
					memcpy(d, out, 32);
				}
				printf("%s %zu ", names[a], n);
				for (int i = 0; i < 32; i++)
					printf("%02x", d[i]);
				printf("\n");
				continue;
			}
			int64_t iters = 0, t0 = now();
			while (now() - t0 < budget) {
				once(a, data, n, out);
				iters++;
			}
			int64_t ns = now() - t0;
			printf("%s %zu %lld\n", names[a], n, (long long)((double)(iters * (int64_t)n) * 1e9 / (double)ns));
		}
	}
	return 0;
}
