/* Structs whose layout C was asked to change: one laid out with every
   field at the next byte is bound @packed, one laid out naturally is
   bound as any other, and the rest are opaque. */
struct pk_attr { char a; int b; } __attribute__((packed));
struct pk_plain { char a; int b; };

#pragma pack(push, 1)
struct pk_pragma { char a; int b; };
#pragma pack(pop)

#pragma pack(push, 8)
struct pk_loose { char a; int b; };
#pragma pack(pop)

#pragma pack(push, 2)
struct pk_two { char a; int b; };
#pragma pack(pop)

struct pk_bytes { char a; char b; } __attribute__((packed));

struct pk_wide { char a; long b; } __attribute__((aligned(16)));

struct pk_nested { char tag; struct pk_attr inner; unsigned char pad[3]; } __attribute__((packed));

struct pk_holds { char a; struct pk_plain p; } __attribute__((packed));

void pk_use(struct pk_attr *a, struct pk_plain *b, struct pk_pragma *c, struct pk_loose *d, struct pk_bytes *e,
            struct pk_two *f, struct pk_wide *g, struct pk_nested *h, struct pk_holds *i);
