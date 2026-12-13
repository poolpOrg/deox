// Package board holds what a chip or core of a freestanding target
// needs to become firmware (docs/microcontrollers.md, step 4): its
// memory map, a linker script written from it, and a board host in C
// that starts the program and gives it the hooks (deox_free.h) over the
// chip's peripherals. `deox build -buildmode=firmware` links the
// program's object with both into an ELF.
//
// There are two kinds. An ESP32's board is the chip's, from its
// reference manual: the second-stage bootloader loads it, and it writes
// to UART0. A Cortex-M core's is the qemu machine its tests run on, from
// qemu's model of it: the core's vector table at the address it resets
// to, code and data in that machine's memory, and Arm semihosting for
// output and exit, which qemu gives every Cortex-M.
//
// Every figure names the document it comes from.
package board

import (
	_ "embed"
	"fmt"
	"strings"
)

// Region is a range of addresses as a linker script's MEMORY has it.
type Region struct {
	Name   string // the script's name: iram, dram, irom, drom, flash or ram
	Attrs  string // rx, rw or r
	Origin uint64
	Length uint64
}

// End is the first address past r.
func (r Region) End() uint64 { return r.Origin + r.Length }

// Chip is what the script and the host need of a chip or core.
type Chip struct {
	Name    string
	Kind    string // "esp" or "cortexm": which script and host
	Machine string // the qemu machine (-M) a board is, or "": a core's, and virt
	Regions []Region
	// The stack, at the top of dram, and the UART the host writes to:
	// its base, the offsets of its FIFO and status registers, where the
	// status register holds the TX FIFO's count, and the FIFO's size.
	// Every board's stack is at the top of its RAM; a Cortex-M's host
	// writes through semihosting, with no UART.
	Stack                     uint64
	UART, FIFO, Status        uint64
	TxCountShift, TxCountMask uint64
	TxFIFO                    uint64
	// A 16550 for the UART at UART instead, and the address of a device
	// whose write ends the machine, or 0: qemu's virt has both.
	UART16550 bool
	Exit      uint64
	Source    string // the document and its tables
}

// The ESP32-C3. Figures from the ESP32-C3 Technical Reference Manual,
// version 1.4:
//   - Internal SRAM 1, 384 KB, is 0x3FC8_0000 to 0x3FCD_FFFF on the data
//     bus and 0x4038_0000 to 0x403D_FFFF on the instruction bus, the
//     same memory in the same order (Table 3.3-1 and section 3.3.2).
//     iram takes its first 64 KB through the instruction bus, and dram
//     the 256 KB after them through the data bus, so the two never
//     alias. The last 64 KB are left to the second-stage bootloader,
//     which runs from SRAM while it loads the app; how much it needs is
//     an open question until a board (step 5) shows it.
//   - Flash is mapped through the cache at 0x4200_0000 to 0x427F_FFFF
//     on the instruction bus and 0x3C00_0000 to 0x3C7F_FFFF on the data
//     bus, read-only, 8 MB each, in 64 KB blocks (Table 3.3-2).
//     irom and drom start 0x20 into their first block: an app image
//     (internal/espimage) must put a flash segment's data at a file
//     offset equal to its address modulo the 64 KB block, and its
//     24-byte header and the first segment's 8-byte header put drom's
//     data at 0x20, where the bootloader looks for the app descriptor
//     (esptool 5.7.0, bin_image.py and cmds.py, elf2image).
//   - UART Controller 0 is at 0x6000_0000 (Table 3.3-3). UART_FIFO_REG
//     is at 0x0000 and UART_STATUS_REG at 0x001C (section 26.6);
//     UART_TXFIFO_CNT is bits 25:16 of the latter (Register 26.19); the
//     TX FIFO is written through APB (Register 26.20) and holds 128
//     bytes by default (UART_TX_SIZE, Register 26.2).
var esp32c3 = Chip{
	Name: "esp32c3",
	Kind: "esp",
	Regions: []Region{
		{"iram", "rx", 0x4038_0000, 64 << 10},
		{"dram", "rw", 0x3FC9_0000, 256 << 10},
		{"irom", "rx", 0x4200_0020, 8<<20 - 0x20},
		{"drom", "r", 0x3C00_0020, 8<<20 - 0x20},
	},
	Stack:        32 << 10,
	UART:         0x6000_0000,
	FIFO:         0x0000,
	Status:       0x001C,
	TxCountShift: 16,
	TxCountMask:  0x3FF,
	TxFIFO:       128,
	Source:       "ESP32-C3 Technical Reference Manual, version 1.4: Tables 3.3-1, 3.3-2 and 3.3-3, section 26.6, Registers 26.2, 26.19 and 26.20",
}

// The Cortex-M33, on qemu's mps2-an505: Arm's MPS2 board with the AN505
// FPGA image, an SSE-200 subsystem. The core resets in the secure state
// with its vector table at 0x1000_0000 (INITSVTOR0_RST, info qtree);
// code goes to the 4 MB of SSRAM there, the secure alias of ssram-0,
// and data, the heap and the stack to the 2 MB of ssram-1 at its secure
// alias 0x3800_0000 (info mtree, cpu-secure-memory-0). Both are RAM to
// the machine, which -kernel loads the ELF into.
var cortexm33 = Chip{
	Name:    "cortexm33",
	Kind:    "cortexm",
	Machine: "mps2-an505",
	Regions: []Region{
		{"flash", "rx", 0x1000_0000, 4 << 20},
		{"ram", "rwx", 0x3800_0000, 2 << 20},
	},
	Stack:  64 << 10,
	Source: "qemu 11.1.1's mps2-an505, info mtree and info qtree",
}

// The Cortex-M0+, on qemu's microbit: the BBC micro:bit's nRF51822, a
// Cortex-M0, which runs the M0+'s ARMv6-M. Its 256 KB of flash at 0,
// where the core finds its vector table, and 16 KB of SRAM at
// 0x2000_0000 (info mtree, cpu-memory-0). The stack takes 12 KB, so
// that a frame finds the 8 KB margin under it (deox_free.h).
var cortexm0p = Chip{
	Name:    "cortexm0p",
	Kind:    "cortexm",
	Machine: "microbit",
	Regions: []Region{
		{"flash", "rx", 0x0000_0000, 256 << 10},
		{"ram", "rwx", 0x2000_0000, 16 << 10},
	},
	Stack:  12 << 10,
	Source: "qemu 11.1.1's microbit, info mtree",
}

var chips = map[string]Chip{"esp32c3": esp32c3, "cortexm33": cortexm33, "cortexm0p": cortexm0p}

// qemuVirt is qemu's riscv32 virt machine under the ESP32-C3's script and
// host, which no target names: what TestRV32VirtBlink runs the C3's
// firmware path on. Its figures are the machine's own device tree
// (qemu-system-riscv32 -M virt,dumpdtb=, qemu 11.1.1): 128 MB of RAM
// at 0x8000_0000 (memory@80000000), an ns16550a at 0x1000_0000
// (serial@10000000, the chosen stdout-path), and SiFive's test device
// at 0x10_0000 (test@100000, whose poweroff value is 0x5555). The
// script's four regions are carved out of the RAM in the C3's order;
// qemu's -kernel loads each where it links, as the bootloader would.
var qemuVirt = Chip{
	Name: "qemuvirt",
	Kind: "esp",
	Regions: []Region{
		{"iram", "rx", 0x8000_0000, 64 << 10},
		{"dram", "rw", 0x8021_0000, 1 << 20},
		{"irom", "rx", 0x8001_0000, 1 << 20},
		{"drom", "r", 0x8011_0000, 1 << 20},
	},
	Stack:     32 << 10,
	UART:      0x1000_0000,
	UART16550: true,
	Exit:      0x10_0000,
	Machine:   "virt",
	Source:    "qemu 11.1.1's riscv32 virt, its device tree (dumpdtb)",
}

// Virt is qemu's riscv32 virt machine as a board for the ESP32-C3's
// script and host, for a test to run the chip's firmware path on.
func Virt() Chip { return qemuVirt }

// Lookup returns the chip a target's Board names, or an error that
// says which chips can be built as firmware.
func Lookup(name string) (Chip, error) {
	if c, ok := chips[name]; ok {
		return c, nil
	}
	var known []string
	for _, n := range []string{"esp32c3/riscv32", "cortexm0p/arm", "cortexm33/arm"} {
		known = append(known, "none-"+n)
	}
	return Chip{}, fmt.Errorf("no firmware for %q yet: -buildmode=firmware builds for %s (docs/microcontrollers.md, step 4)", name, strings.Join(known, ", "))
}

// Region returns the chip's region of that name.
func (c Chip) Region(name string) Region {
	for _, r := range c.Regions {
		if r.Name == name {
			return r
		}
	}
	panic("board: no region " + name)
}

//go:embed files/esp.ld
var espScript string

//go:embed files/esp_host.c
var espHost string

//go:embed files/cortexm.ld
var cortexmScript string

//go:embed files/cortexm_host.c
var cortexmHost string

// Script is the chip's linker script: its kind's under its MEMORY.
func (c Chip) Script() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "/* %s, written by deox from internal/board. Figures: %s. */\n", c.Name, c.Source)
	sb.WriteString("MEMORY {\n")
	for _, r := range c.Regions {
		fmt.Fprintf(&sb, "\t%s (%s) : ORIGIN = 0x%08X, LENGTH = 0x%X\n", r.Name, r.Attrs, r.Origin, r.Length)
	}
	sb.WriteString("}\n")
	fmt.Fprintf(&sb, "_stack_size = 0x%X;\n", c.Stack)
	sb.WriteString(map[string]string{"esp": espScript, "cortexm": cortexmScript}[c.Kind])
	return sb.String()
}

// Host is the board host's C source for the chip.
func (c Chip) Host() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "/* The board host of %s, from internal/board. Figures: %s. */\n", c.Name, c.Source)
	if c.Kind == "cortexm" {
		sb.WriteString(cortexmHost)
		return sb.String()
	}
	fmt.Fprintf(&sb, "#define UART_BASE 0x%Xu\n#define UART_FIFO_OFF 0x%Xu\n#define UART_STATUS_OFF 0x%Xu\n", c.UART, c.FIFO, c.Status)
	if c.UART16550 {
		sb.WriteString("#define UART_16550 1\n")
	}
	if c.Exit != 0 {
		fmt.Fprintf(&sb, "#define EXIT_BASE 0x%Xu\n", c.Exit)
	}
	fmt.Fprintf(&sb, "#define UART_TXCNT_SHIFT %d\n#define UART_TXCNT_MASK 0x%Xu\n#define UART_TXFIFO %d\n", c.TxCountShift, c.TxCountMask, c.TxFIFO)
	sb.WriteString(espHost)
	return sb.String()
}
