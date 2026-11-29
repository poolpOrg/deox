/* What examples/mobile's apps do with libgreet, from C (TestMobileLibrary,
 * docs/mobile.md, step 6): the C exports as Swift calls them and, on
 * Linux, the JNI exports as Android's runtime calls them, with a JNIEnv
 * of this file's whose functions check that they are called on the
 * thread the native method was called on, as ART's CheckJNI does. */
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "libgreet.h"

static int hello(const char *name, char *out, size_t cap) {
	uint64_t n = greet_hello(name, strlen(name), out, cap);
	if (n <= cap) {
		out[n] = 0;
	}
	return (int)n;
}

#ifdef __linux__
/* A jstring of this file's: the bytes, NUL-terminated. */
struct jstr {
	char *s;
};

static pthread_t caller;
static int wrong_thread, released;

static void on_caller(void) {
	if (!pthread_equal(pthread_self(), caller)) {
		wrong_thread++;
	}
}

static void *new_string_utf(void *env, const char *s) {
	struct jstr *j = malloc(sizeof *j);
	(void)env;
	on_caller();
	j->s = malloc(strlen(s) + 1);
	memcpy(j->s, s, strlen(s) + 1);
	return j;
}

static int get_string_utf_length(void *env, void *s) {
	(void)env;
	on_caller();
	return (int)strlen(((struct jstr *)s)->s);
}

static const char *get_string_utf_chars(void *env, void *s, unsigned char *copy) {
	(void)env;
	on_caller();
	if (copy) {
		*copy = 0;
	}
	return ((struct jstr *)s)->s;
}

static void release_string_utf_chars(void *env, void *s, const char *chars) {
	(void)env;
	on_caller();
	if (chars == ((struct jstr *)s)->s) {
		released++;
	}
}

/* jni.h's JNINativeInterface_, as far as the slots greet calls. */
static struct {
	void *before[167];
	void *(*new_string_utf)(void *, const char *);
	int (*get_string_utf_length)(void *, void *);
	const char *(*get_string_utf_chars)(void *, void *, unsigned char *);
	void (*release_string_utf_chars)(void *, void *, const char *);
	void *after[61];
} table = {{0}, new_string_utf, get_string_utf_length, get_string_utf_chars, release_string_utf_chars, {0}};
static void *env = &table;

static void *call_hello(void *arg) {
	struct jstr name = {arg};
	struct jstr *r;
	caller = pthread_self();
	r = (struct jstr *)Java_org_deox_greet_Greet_hello(&env, NULL, &name);
	printf("jni hello=%s\n", r->s);
	free(r->s);
	free(r);
	return NULL;
}

static void jni(void) {
	pthread_t t;
	char name[] = "Kotlin";
	printf("jni add=%d sum=%lld\n", Java_org_deox_greet_Greet_add(&env, NULL, 2, 3),
	       (long long)Java_org_deox_greet_Greet_sum(&env, NULL, 100));
	call_hello(name);
	/* A thread of the host's, as an app's worker calling in. */
	pthread_create(&t, NULL, call_hello, name);
	pthread_join(t, NULL);
	printf("jni wrong thread=%d released=%d\n", wrong_thread, released);
}
#endif

int main(void) {
	char buf[64], small[4];
	printf("add=%d sum=%lld\n", greet_add(2, 3), (long long)greet_sum(100));
	printf("hello=%d %s\n", hello("Swift", buf, sizeof buf), buf);
	printf("hello=%d %s\n", hello("  ", buf, sizeof buf), buf);
	printf("short=%d\n", hello("Swift", small, sizeof small));
#ifdef __linux__
	jni();
#endif
	return 0;
}
