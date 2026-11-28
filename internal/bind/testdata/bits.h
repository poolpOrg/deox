#include <stdint.h>
#include <stdbool.h>
/* Bit-fields as C headers write them: one word of flags, runs between
   other fields, a signed width, a bool, unnamed padding and a unit
   ended by a zero width, a 40-bit field, a struct whose bit-fields
   start its alignment, and what cannot be bound. */
struct bf_word { unsigned a : 1; unsigned b : 3; unsigned : 4; unsigned c : 24; };
struct bf_mixed { char tag; unsigned lo : 3; unsigned hi : 30; uint8_t x; int s : 5; bool on : 1; unsigned : 0; unsigned z : 2; uint64_t big : 40; };
struct bf_short { uint16_t kind : 4, len : 12; uint8_t t; };
struct bf_raise { unsigned f : 3; char c; };
struct bf_one { int neg : 1; };
struct bf_char { char k : 3; };
struct bf_packed { unsigned a : 3; unsigned b : 7; } __attribute__((packed));
struct bf_across { char c; unsigned a : 20; };
void bf_bad(struct bf_one *o, struct bf_char *c, struct bf_packed *p, struct bf_across *a);
