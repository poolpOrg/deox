/* The sections of a deox program as firmware for an ESP32 RISC-V chip
 * (docs/microcontrollers.md, step 4). The entry and what must run from
 * RAM go to iram; code to irom and read-only data to drom, both flash
 * mapped through the cache; data, bss, the heap and the stack to dram,
 * which the second-stage bootloader loads. */
ENTRY(_start)

SECTIONS
{
	.iram.text : ALIGN(4)
	{
		KEEP(*(.iram.entry))
		*(.iram.text .iram.text.*)
	} > iram

	.text : ALIGN(4)
	{
		*(.text .text.*)
	} > irom

	/* The app descriptor first in drom, where the image's first flash
	 * segment starts (internal/espimage). */
	.flash.appdesc : ALIGN(16)
	{
		KEEP(*(.flash.appdesc))
	} > drom

	.rodata : ALIGN(16)
	{
		*(.rodata .rodata.* .srodata .srodata.*)
	} > drom

	.data : ALIGN(16)
	{
		*(.data .data.* .sdata .sdata.*)
	} > dram

	.bss (NOLOAD) : ALIGN(16)
	{
		_bss_start = .;
		*(.bss .bss.* .sbss .sbss.* COMMON)
		. = ALIGN(16);
		_bss_end = .;
	} > dram

	_heap_start = _bss_end;
	_stack_top = ORIGIN(dram) + LENGTH(dram);
	_stack_bottom = _stack_top - _stack_size;
	_heap_end = _stack_bottom;
	ASSERT(_heap_start <= _heap_end, "the program's data leaves no room for its stack in dram")

	/DISCARD/ : { *(.eh_frame .eh_frame_hdr .comment .note .note.*) }
}
