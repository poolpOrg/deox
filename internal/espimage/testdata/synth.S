/* An ELF for the paths of esptool's elf2image that a deox firmware
 * does not take: no app descriptor, a RAM segment larger than the gap
 * before a flash segment (split, the rest written after), two flash
 * segments in their own pages, an .init_array merged into the .data it
 * follows, and a RAM section apart from the others. Built by gen.sh. */
	.section .iram.text, "ax"
	.globl _start
_start:
	j _start

	.section .text, "ax"
	.rept 37
	.word 0x00000013
	.endr

	.section .rodata, "a"
	.set i, 0
	.rept 301
	.byte (i * 13 + 5) & 255
	.set i, i + 1
	.endr

	.section .data, "aw"
	.set i, 0
	.rept 70001
	.byte (i * 7 + 3) & 255
	.set i, i + 1
	.endr

	.section .data2, "aw"
	.word 0xdeadbeef, 0x01234567

	.section .init_array, "aw"
	.p2align 2
	.word _start
