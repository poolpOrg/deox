#include <stdio.h>
#include <stdlib.h>

typedef struct node { struct node *l, *r; } node;

static node *make(int d) {
	node *n = malloc(sizeof *n);
	if (d == 0) { n->l = n->r = NULL; }
	else { n->l = make(d - 1); n->r = make(d - 1); }
	return n;
}
static long check(node *n) { return n->l ? 1 + check(n->l) + check(n->r) : 1; }
static void release(node *n) { if (n->l) { release(n->l); release(n->r); } free(n); }

int main(int argc, char **argv) {
	int n = argc > 1 ? atoi(argv[1]) : 18, min = 4;
	int max = n > min + 2 ? n : min + 2;
	node *s = make(max + 1);
	printf("stretch tree of depth %d\t check: %ld\n", max + 1, check(s));
	release(s);
	node *ll = make(max);
	for (int d = min; d <= max; d += 2) {
		long it = 1L << (max - d + min), sum = 0;
		for (long i = 0; i < it; i++) { node *t = make(d); sum += check(t); release(t); }
		printf("%ld\t trees of depth %d\t check: %ld\n", it, d, sum);
	}
	printf("long lived tree of depth %d\t check: %ld\n", max, check(ll));
	release(ll);
	return 0;
}
