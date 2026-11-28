/* 2 MiB into the virt machine's RAM, which starts at 1 GiB: qemu puts
 * the device tree at its start. */
ENTRY(_start)
SECTIONS {
	. = 0x40200000;
	.text.boot : { *(.text.boot) }
	.text : { *(.text .text.*) }
	.rodata : { *(.rodata .rodata.*) }
	.data : { *(.data .data.*) }
	.bss : { *(.bss .bss.* COMMON) }
	/DISCARD/ : { *(.eh_frame*) *(.note*) *(.comment) }
}
