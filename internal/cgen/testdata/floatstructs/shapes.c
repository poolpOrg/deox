/* What main.dx calls: small structs of floats by value, both ways, and
 * through callbacks of the program's. */
typedef struct { float x, y; } FPoint;
typedef struct { float r, g, b, a; } FColor;

FPoint Shape_Mid(FPoint a, FPoint b) {
	FPoint m = { (a.x + b.x) / 2, (a.y + b.y) / 2 };
	return m;
}

FColor Shape_Blend(FColor a, FColor b, float t) {
	FColor c = { a.r + (b.r - a.r) * t, a.g + (b.g - a.g) * t, a.b + (b.b - a.b) * t, a.a + (b.a - a.a) * t };
	return c;
}

/* More arguments than there are registers for: the last ones go on the
 * stack. */
float Shape_Sum(FColor a, FColor b, FColor c, FPoint p, FPoint q, FPoint r) {
	return a.r + a.a + b.g + c.b + p.x + q.y + r.x + r.y;
}

FColor Shape_Paint(FColor (*shade)(FPoint, FColor), FPoint at) {
	FColor base = { 0.25f, 0.5f, 0.75f, 1 };
	FColor c = shade(at, base);
	c.a /= 2;
	return c;
}

FPoint Shape_Walk(FPoint (*step)(FPoint, float), int n) {
	FPoint p = { 0, 0 };
	for (int i = 0; i < n; i++) p = step(p, (float)i);
	return p;
}
