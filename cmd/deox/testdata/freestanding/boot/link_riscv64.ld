/* 2 MiB into the virt machine's RAM, which starts at 2 GiB: OpenSBI is
 * below, and jumps here. */
ENTRY(_start)
SECTIONS {
	. = 0x80200000;
	.text.boot : { *(.text.boot) }
	.text : { *(.text .text.*) }
	.rodata : { *(.rodata .rodata.* .srodata .srodata.*) }
	.data : { *(.data .data.* .sdata .sdata.*) }
	.bss : { *(.bss .bss.* .sbss .sbss.* COMMON) }
	/DISCARD/ : { *(.eh_frame*) *(.note*) *(.comment) *(.riscv.attributes) }
}
