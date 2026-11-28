/* The entry of the riscv64 kernel, in supervisor mode on qemu's virt
 * machine, where OpenSBI jumps to it: a stack, the floating-point unit
 * on, and Sv39 paging on over the root table the deoxlang half exports
 * (boot_l1): the first GiB, where the UART and the test device are,
 * and the third, RAM, each as one gigapage. Then host_main. */
	.section .text.boot, "ax"
	.globl _start
_start:
	la sp, stack_top
	li t0, (1 << 13)		/* sstatus.FS: initial */
	csrs sstatus, t0
	csrw fcsr, zero

	la t0, boot_l1
	li t1, 0xc7			/* D, A, W, R, V: no execution */
	sd t1, 0(t0)
	li t1, ((0x80000000 >> 12) << 10) | 0xcf	/* D, A, X, W, R, V */
	sd t1, 16(t0)
	srli t0, t0, 12
	li t1, 8			/* Sv39 */
	slli t1, t1, 60
	or t0, t0, t1
	sfence.vma
	csrw satp, t0
	sfence.vma

	mv fp, zero
	mv ra, zero
	call host_main
1:	wfi
	j 1b

	.bss
	.align 16
	.globl boot_stack
boot_stack:
	.skip 1 << 20
stack_top:
