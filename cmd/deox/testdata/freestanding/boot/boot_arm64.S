/* The entry of the arm64 kernel, at EL1 on qemu's virt machine: a
 * stack, the FP and SIMD registers turned on, and the MMU on over the
 * level 1 table the deoxlang half exports (boot_l1): the first GiB as
 * device memory, where the UART is, and the second, RAM, as normal
 * memory, without which an unaligned access would fault. Then
 * host_main. */
	.section .text.boot, "ax"
	.globl _start
_start:
	ldr x1, =stack_top
	mov sp, x1
	mov x1, #(3 << 20)		/* CPACR_EL1.FPEN */
	msr cpacr_el1, x1
	isb

	ldr x1, =boot_l1
	ldr x2, =((1 << 10) | (0 << 2) | 1)			/* AF, device, block */
	str x2, [x1]
	ldr x2, =(0x40000000 | (1 << 10) | (3 << 8) | (1 << 2) | 1)	/* AF, inner shareable, normal, block */
	str x2, [x1, #8]
	ldr x1, =0xFF00			/* MAIR: 0 device nGnRnE, 1 normal write-back */
	msr mair_el1, x1
	ldr x1, =(25 | (1 << 8) | (1 << 10) | (3 << 12) | (1 << 23) | (2 << 32))	/* 39-bit VA, write-back walks, 4 KiB granule, no TTBR1, 40-bit PA */
	msr tcr_el1, x1
	ldr x1, =boot_l1
	msr ttbr0_el1, x1
	dsb sy
	isb
	tlbi vmalle1
	dsb sy
	isb
	mrs x1, sctlr_el1
	orr x1, x1, #(1 << 0)		/* M */
	orr x1, x1, #(1 << 2)		/* C */
	orr x1, x1, #(1 << 12)		/* I */
	bic x1, x1, #(1 << 1)		/* A: no alignment faults */
	msr sctlr_el1, x1
	isb

	mov x29, #0
	mov x30, #0
	bl host_main
1:	wfe
	b 1b

	.bss
	.align 16
	.globl boot_stack
boot_stack:
	.skip 1 << 20
stack_top:
