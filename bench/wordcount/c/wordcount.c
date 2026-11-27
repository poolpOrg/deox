/* Concurrent word counter: one thread per file, count whitespace-separated
 * fields, print per-file counts and a total. Mirrors examples/wordcount.dx. */
#include <ctype.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>

struct job {
	const char *path;
	size_t count;
	int err;
};

static void *count_words(void *arg)
{
	struct job *j = arg;
	FILE *f = fopen(j->path, "rb");
	if (f == NULL) { j->err = 1; return NULL; }
	struct stat st;
	if (fstat(fileno(f), &st) != 0) { j->err = 1; fclose(f); return NULL; }
	size_t len = (size_t)st.st_size;
	char *buf = malloc(len);
	if (buf == NULL || fread(buf, 1, len, f) != len) { j->err = 1; fclose(f); free(buf); return NULL; }
	fclose(f);
	if (len == 0) { j->err = 2; free(buf); return NULL; }
	size_t n = 0;
	int in_word = 0;
	for (size_t i = 0; i < len; i++) {
		if (isspace((unsigned char)buf[i])) {
			in_word = 0;
		} else if (!in_word) {
			in_word = 1;
			n++;
		}
	}
	free(buf);
	j->count = n;
	return NULL;
}

int main(int argc, char **argv)
{
	int nfiles = argc - 1;
	struct job *jobs = calloc((size_t)nfiles, sizeof *jobs);
	pthread_t *threads = calloc((size_t)nfiles, sizeof *threads);
	for (int i = 0; i < nfiles; i++) {
		jobs[i].path = argv[i + 1];
		pthread_create(&threads[i], NULL, count_words, &jobs[i]);
	}
	size_t total = 0;
	for (int i = 0; i < nfiles; i++) {
		pthread_join(threads[i], NULL);
		if (jobs[i].err == 1)
			printf("%s: io error\n", jobs[i].path);
		else if (jobs[i].err == 2)
			printf("%s: empty\n", jobs[i].path);
		else {
			printf("%s: %zu\n", jobs[i].path, jobs[i].count);
			total += jobs[i].count;
		}
	}
	printf("total: %zu\n", total);
	free(jobs);
	free(threads);
	return 0;
}
