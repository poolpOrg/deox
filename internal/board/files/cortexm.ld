/* The sections of a deox program as firmware for a Cortex-M core on its
 * qemu machine (docs/microcontrollers.md, step 4). The vector table
 * first in flash, where the core resets to; code, read-only data and
 * .data's image after it; .data, copied there at reset, .bss, the heap
 * and the stack in ram. */
ENTRY(board_reset)

SECTIONS
{
	.vectors : ALIGN(4)
	{
		KEEP(*(.vectors))
	} > flash

	.text : ALIGN(4)
	{
		*(.text .text.*)
	} > flash

	.rodata : ALIGN(4)
	{
		*(.rodata .rodata.*)
	} > flash

	.ARM.exidx : ALIGN(4)
	{
		*(.ARM.exidx .ARM.exidx.*)
	} > flash

	.data : ALIGN(8)
	{
		_data_start = .;
		*(.data .data.*)
		. = ALIGN(8);
		_data_end = .;
	} > ram AT> flash
	_data_load = LOADADDR(.data);

	.bss (NOLOAD) : ALIGN(8)
	{
		_bss_start = .;
		*(.bss .bss.* COMMON)
		. = ALIGN(8);
		_bss_end = .;
	} > ram

	_heap_start = _bss_end;
	_stack_top = ORIGIN(ram) + LENGTH(ram);
	_stack_bottom = _stack_top - _stack_size;
	_heap_end = _stack_bottom;
	ASSERT(_heap_start <= _heap_end, "the program's data leaves no room for its stack in ram")

	/DISCARD/ : { *(.comment .note .note.* .ARM.attributes) }
}
