/* At 1 MiB, the multiboot headers first; .text.boot is its own section
 * so TestBoot can see what @section put there. */
ENTRY(_start)
SECTIONS {
	. = 1M;
	.text.boot : { KEEP(*(.multiboot)) *(.text.boot) }
	.text : { *(.text .text.*) }
	.rodata : { *(.rodata .rodata.*) }
	.data : { *(.data .data.*) }
	.bss : { *(.bss .bss.* COMMON) }
	/DISCARD/ : { *(.eh_frame*) *(.note*) *(.comment) }
}
