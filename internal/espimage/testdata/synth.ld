/* The layout of synth.S, for gen.sh: a region for each place a section
 * goes, so that ld.lld writes no gap between them into the file. */
ENTRY(_start)
MEMORY
{
	iram (rx) : ORIGIN = 0x40380000, LENGTH = 0x10000
	irom (rx) : ORIGIN = 0x42000200, LENGTH = 0x10000
	drom (r) : ORIGIN = 0x3C010040, LENGTH = 0x10000
	dram (rw) : ORIGIN = 0x3FC90000, LENGTH = 0x20000
	dram2 (rw) : ORIGIN = 0x3FCB0000, LENGTH = 0x1000
}
SECTIONS
{
	.iram.text : { *(.iram.text) } > iram
	.text : { *(.text) } > irom
	.rodata : { *(.rodata) } > drom
	.data : { *(.data) } > dram
	.init_array : { *(.init_array) } > dram
	.data2 : { *(.data2) } > dram2
}
