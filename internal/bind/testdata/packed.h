/* Structs whose layout C was asked to change: those that change are
   opaque, and the one that does not is bound. */
struct pk_attr { char a; int b; } __attribute__((packed));
struct pk_plain { char a; int b; };

#pragma pack(push, 1)
struct pk_pragma { char a; int b; };
#pragma pack(pop)

#pragma pack(push, 8)
struct pk_loose { char a; int b; };
#pragma pack(pop)

struct pk_bytes { char a; char b; } __attribute__((packed));

void pk_use(struct pk_attr *a, struct pk_plain *b, struct pk_pragma *c, struct pk_loose *d, struct pk_bytes *e);
