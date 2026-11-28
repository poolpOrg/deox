/* The entry of the arm64 kernel, at EL1 on qemu's virt machine: a
 * stack, the FP and SIMD registers turned on, and then the deoxlang
 * half's mmu_on, which maps memory and turns the MMU on, and
 * host_main. */
	.section .text.boot, "ax"
	.globl _start
_start:
	ldr x1, =stack_top
	mov sp, x1
	mov x1, #(3 << 20)		/* CPACR_EL1.FPEN */
	msr cpacr_el1, x1
	isb

	bl mmu_on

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
