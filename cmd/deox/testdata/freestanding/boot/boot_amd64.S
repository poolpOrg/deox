/* The entry of the x86-64 kernel: multiboot headers, then 32-bit code
 * that identity-maps the first GiB in 2 MiB pages over the tables the
 * deoxlang half exports (boot_pml4, boot_pdpt, boot_pd), turns on long
 * mode and SSE, and calls host_main(magic, info) in 64-bit code.
 * qemu's -kernel loads multiboot 1 only; GRUB reads the multiboot 2
 * header. */
	.section .multiboot, "a"
	.align 8
mb2_header:
	.long 0xE85250D6, 0, mb2_end - mb2_header
	.long -(0xE85250D6 + 0 + (mb2_end - mb2_header))
	.short 0, 0
	.long 8
mb2_end:
	.align 4
	.long 0x1BADB002, 0x00000003, -(0x1BADB002 + 0x00000003)

	.section .text.boot, "ax"
	.code32
	.globl _start
_start:
	cli
	movl %eax, boot_magic
	movl %ebx, boot_info
	movl $stack_top, %esp

	movl $boot_pdpt, %eax
	orl $3, %eax
	movl %eax, boot_pml4
	movl $boot_pd, %eax
	orl $3, %eax
	movl %eax, boot_pdpt
	xorl %ecx, %ecx
1:	movl %ecx, %eax
	shll $21, %eax
	orl $0x83, %eax			/* present, writable, 2 MiB */
	movl %eax, boot_pd(,%ecx,8)
	movl $0, boot_pd+4(,%ecx,8)
	incl %ecx
	cmpl $512, %ecx
	jne 1b

	movl $boot_pml4, %eax
	movl %eax, %cr3
	movl %cr4, %eax
	orl $((1 << 5) | (1 << 9) | (1 << 10)), %eax	/* PAE, OSFXSR, OSXMMEXCPT */
	movl %eax, %cr4
	movl $0xC0000080, %ecx		/* EFER */
	rdmsr
	orl $(1 << 8), %eax		/* LME */
	wrmsr
	movl %cr0, %eax
	andl $~(1 << 2), %eax		/* no x87 emulation */
	orl $((1 << 31) | (1 << 1)), %eax	/* paging, MP */
	movl %eax, %cr0
	lgdt gdt_ptr
	ljmp $8, $long_mode

	.code64
long_mode:
	movw $16, %ax
	movw %ax, %ds
	movw %ax, %es
	movw %ax, %ss
	xorw %ax, %ax
	movw %ax, %fs
	movw %ax, %gs
	movq $stack_top, %rsp
	xorl %ebp, %ebp
	movl boot_magic, %edi
	movl boot_info, %esi
	call host_main
2:	hlt
	jmp 2b

	.section .rodata
	.align 16
gdt:
	.quad 0
	.quad 0x00AF9A000000FFFF	/* 64-bit code */
	.quad 0x00CF92000000FFFF	/* data */
gdt_ptr:
	.short gdt_ptr - gdt - 1
	.long gdt

	.bss
	.align 16
	.globl boot_stack
boot_stack:
	.skip 1 << 20
stack_top:
boot_magic:
	.long 0
boot_info:
	.long 0
