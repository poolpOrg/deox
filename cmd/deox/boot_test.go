package main

import (
	"archive/tar"
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/target"
)

// TestBoot boots a kernel whose work is deox code (docs/
// freestanding.md, step 5): a multiboot kernel for x86-64 under
// qemu-system-x86_64, one for arm64's virt machine under
// qemu-system-aarch64, and one for riscv64's under qemu-system-riscv64,
// which OpenSBI starts in supervisor mode (docs/targets.md, step 3). The boot code is a function written in assembly in the deox half
// (docs/asm.md, #963), with no .S file: it turns paging on
// over page tables the deox half exports, with @align(4096) and
// @export; the host is C with no library, which finds the initrd
// where the boot loader put it and calls dx_start. The deox half
// drives the serial port, through an @mmio register map on arm64's PL011, volatile on
// riscv64's 16550 and through the host's port I/O on x86-64's 16550, counts what it sends
// with an atomic, decompresses the initrd, a tar archive under zstd,
// prints its listing, takes timer interrupts, one of them with main's
// stack all but used, on a stack of the handler's own whose limit its
// checks see (#2447), and then has the last one's handler overflow a
// u8: the panic's message must reach the serial port, main's cleanup
// must not run, and qemu must end with the host's status for a panic. The link must keep @section's code in .text.boot and
// @align's tables on a page. Each kernel is built twice per backend,
// release and -g, whose runtime is compiled at -O0: the host links no
// compiler-rt or libgcc, and an interrupt's frame lands below the
// stack pointer, where an unoptimized leaf keeps its locals unless the
// IR's functions say noredzone (#2479, #2468).
func TestBoot(t *testing.T) {
	slow(t, "builds two kernels and boots them under qemu")
	boot, _ := filepath.Abs("testdata/freestanding/boot")
	cache, dir := t.TempDir(), t.TempDir()

	// The initrd: a tar archive made here, compressed by deox's own
	// zstd, whose decompressor the kernel runs.
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	motd := strings.Repeat("deox ", 200)
	for _, m := range []struct {
		name, body string
		dir        bool
	}{{"hello.txt", "hello\n", false}, {"etc/", "", true}, {"etc/motd", motd, false}} {
		h := &tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.body)), ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR, Typeflag: tar.TypeReg}
		if m.dir {
			h.Mode, h.Typeflag = 0o755, tar.TypeDir
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(m.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	tarPath, initrd := filepath.Join(dir, "initrd.tar"), filepath.Join(dir, "initrd.tar.zst")
	if err := os.WriteFile(tarPath, archive.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := cli(t, cache, dir, "", "run", filepath.Join(boot, "mkinitrd", "mkinitrd.dx"), tarPath, initrd); code != 0 {
		t.Fatalf("mkinitrd: exit %d\n%s%s", code, out, errs)
	}
	lines := []string{
		fmt.Sprintf("initrd: %d bytes of tar", archive.Len()),
		"644      6 hello.txt",
		"755      0 etc/",
		"644   1000 etc/motd",
	}
	sent := 0
	for _, l := range lines {
		sent += len(l) + 1
	}
	want := strings.Join(lines, "\n") + fmt.Sprintf("\n3 members, 1006 bytes; %d bytes sent before this line\n3 timer interrupts taken\na tick taken with main's stack all but used: true\nthe handler's checks see its own stack: true\nfloats kept across 20 timer interrupts: true\na panic in the handler, 3 members kept\npanic: integer overflow in +\n", sent)
	// The handler's own stack, which each entry moves to (#2447): the
	// kernel says how much of it the interrupts wrote, which differs by
	// backend and mode; it must leave the margin, which every checked
	// frame keeps under it, unwritten.
	irqUsed := regexp.MustCompile(`(?m)^the interrupt stack: ([0-9]+) of ([0-9]+) bytes used\n`)

	for _, c := range []struct {
		arch, triple, qemu, table string
		status                    int
	}{
		// isa-debug-exit ends qemu with (code << 1) | 1, the host's 3.
		{"amd64", "x86_64-none-elf", "qemu-system-x86_64", "boot_pml4", 7},
		// Semihosting ends it with the code itself.
		{"arm64", "aarch64-none-elf", "qemu-system-aarch64", "boot_l1", 3},
		// So does the virt machine's SiFive test device.
		{"riscv64", "riscv64-unknown-elf", "qemu-system-riscv64", "boot_l1", 3},
	} {
		// Release, and -g, whose runtime is compiled at -O0: the host
		// links no compiler-rt or libgcc, so a helper the runtime calls
		// only when not optimized fails the link (#2468).
		for _, mode := range []string{"", "-g"} {
			for _, backend := range []string{"c", "llvm"} {
				name := c.arch + "/" + backend
				if mode != "" {
					name += "/" + strings.TrimPrefix(mode, "-")
				}
				t.Run(name, func(t *testing.T) {
					dir := filepath.Join(dir, strings.ReplaceAll(name, "/", "-"))
					if err := os.Mkdir(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					for _, tool := range []string{"clang", "ld.lld", c.qemu} {
						if _, err := exec.LookPath(tool); err != nil {
							t.Skipf("no %s to build and boot a kernel for %s", tool, c.arch)
						}
					}
					probe := exec.Command("clang", "--target="+c.triple, "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
					probe.Stdin = strings.NewReader("int x;\n")
					if probe.Run() != nil {
						t.Skipf("this clang has no backend for %s", c.arch)
					}
					obj := filepath.Join(dir, c.arch+"-kernel.o")
					bargs := []string{"build", "-backend=" + backend, "-target", "none/" + c.arch, "-o", obj, filepath.Join(boot, "kernel")}
					if mode != "" {
						bargs = append([]string{"build", mode}, bargs[1:]...)
					}
					if out, errs, code := cli(t, cache, dir, "", bargs...); code != 0 {
						t.Fatalf("deox %s: exit %d\n%s%s", strings.Join(bargs, " "), code, out, errs)
					}
					run := func(name string, args ...string) {
						t.Helper()
						if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
							t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
						}
					}
					// The object's ABI, which riscv64's link checks object by
					// object; the boot code turns its floating-point unit on.
					abi := []string{"--target=" + c.triple}
					cflags := []string{"-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-pic", "-fno-stack-protector"}
					switch c.arch {
					case "amd64":
						cflags = append(cflags, "-mgeneral-regs-only", "-mno-red-zone")
					case "arm64":
						cflags = append(cflags, "-mgeneral-regs-only")
					case "riscv64":
						abi = append(abi, target.FreeArchFlags(target.Target{OS: "none", Arch: "riscv64"})...)
					}
					// No assembly file: the entry is a function written in
					// assembly in the deox half, boot_ARCH.dx (docs/asm.md,
					// #963), and so are the early stack and the headers.
					hostObj := filepath.Join(dir, c.arch+"-host.o")
					run("clang", append(append(abi, cflags...), "-c", filepath.Join(boot, "host.c"), "-o", hostObj)...)
					kernel := filepath.Join(dir, c.arch+"-kernel.elf")
					run("ld.lld", "-nostdlib", "-static", "-T", filepath.Join(boot, "link_"+c.arch+".ld"), "-o", kernel, hostObj, obj)

					checkPlacement(t, kernel, c.table)
					checkAsm(t, kernel, c.arch)

					args := []string{"-m", "128", "-display", "none", "-serial", "stdio", "-monitor", "none", "-no-reboot"}
					switch c.arch {
					case "amd64":
						// qemu loads a multiboot kernel only as a 32-bit ELF; the
						// code in it is what the 64-bit link made. llvm-objcopy
						// writes elf32-i386 on any host; the host's binutils
						// only where it is x86's (aarch64's has no i386 target),
						// else x86-64's cross binutils.
						objcopy := llvmTool("llvm-objcopy")
						if objcopy == "" {
							for _, name := range []string{"x86_64-linux-gnu-objcopy", "objcopy"} {
								if name == "objcopy" && runtime.GOARCH != "amd64" && runtime.GOARCH != "386" {
									continue
								}
								if p, err := exec.LookPath(name); err == nil {
									objcopy = p
									break
								}
							}
						}
						if objcopy == "" {
							t.Skip("no objcopy that writes elf32-i386 (llvm-objcopy, or x86_64-linux-gnu-objcopy off x86): the amd64 kernel is not booted on this host")
						}
						k32 := filepath.Join(dir, "kernel32.elf")
						run(objcopy, "-O", "elf32-i386", kernel, k32)
						args = append(args, "-kernel", k32, "-initrd", initrd, "-device", "isa-debug-exit,iobase=0xf4,iosize=0x04")
					case "arm64", "riscv64":
						// The generic loader puts the initrd in RAM after its
						// length, where the host looks.
						data, err := os.ReadFile(initrd)
						if err != nil {
							t.Fatal(err)
						}
						blob := binary.LittleEndian.AppendUint64(nil, uint64(len(data)))
						blobPath := filepath.Join(dir, "initrd.bin")
						if err := os.WriteFile(blobPath, append(blob, data...), 0o644); err != nil {
							t.Fatal(err)
						}
						if c.arch == "arm64" {
							args = append(args, "-M", "virt", "-cpu", "cortex-a57", "-semihosting-config", "enable=on,target=native",
								"-kernel", kernel, "-device", "loader,file="+blobPath+",addr=0x44000000,force-raw=on")
						} else {
							args = append(args, "-M", "virt", "-bios", "default",
								"-kernel", kernel, "-device", "loader,file="+blobPath+",addr=0x84000000,force-raw=on")
						}
					}
					// A kernel that hangs rather than ending is the failure a
					// timeout catches; a booted one takes a second or two.
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
					defer cancel()
					var stdout, stderr bytes.Buffer
					cmd := exec.CommandContext(ctx, c.qemu, args...)
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					err := cmd.Run()
					if ctx.Err() != nil {
						t.Fatalf("the kernel did not end in two minutes; the serial port said:\n%s", stdout.String())
					}
					if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != c.status {
						t.Errorf("qemu ended with %v, want status %d for the host's panic\n%s", err, c.status, stderr.String())
					}
					got := stdout.String()
					if c.arch == "riscv64" {
						// OpenSBI's banner comes first, on the same port.
						if i := strings.Index(got, "initrd: "); i > 0 {
							got = got[i:]
						}
					}
					if m := irqUsed.FindStringSubmatch(got); m == nil {
						t.Errorf("the kernel did not say how much of the interrupt stack it used:\n%s", got)
					} else {
						used, _ := strconv.Atoi(m[1])
						size, _ := strconv.Atoi(m[2])
						margin := int(framesplit.FreeMargin(nil))
						t.Logf("%s: the interrupt stack: %d of %d bytes used, the margin %d under them", name, used, size, margin)
						if used == 0 || used+margin > size {
							t.Errorf("the interrupt stack: %d of %d bytes used, want some, and the margin, %d, left under them", used, size, margin)
						}
						got = irqUsed.ReplaceAllString(got, "")
					}
					// A panic in the handler does not unwind the code it
					// interrupted (#2447): main's cleanup does not run.
					if strings.Contains(got, "cleanup ran") {
						t.Errorf("the handler's panic unwound main, whose cleanup ran:\n%s", got)
					}
					if got != want {
						t.Errorf("the serial port said:\n%s\nwant:\n%s", got, want)
					}
				})
			}
		}
	}
}

// checkAsm reads the linked kernel for what inline assembly took over
// from C and the boot code (docs/asm.md, step 4): the x86-64 port I/O
// is no C function, and the arm64 boot code calls the deox half's
// mmu_on to turn the MMU on.
func checkAsm(t *testing.T, kernel, arch string) {
	t.Helper()
	f, err := elf.Open(kernel)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, s := range syms {
		found[s.Name] = true
	}
	switch arch {
	case "amd64":
		for _, name := range []string{"port_out8", "port_in8"} {
			if found[name] {
				t.Errorf("the kernel has a symbol %s: the port I/O is inline assembly in boot_amd64.dx", name)
			}
		}
	case "arm64":
		if !found["mmu_on"] {
			t.Error("the kernel has no symbol mmu_on")
		}
	}
}

// checkPlacement reads the linked kernel: uart_init, which @section
// put in .text.boot, is there; the table the boot code maps memory
// with is on a page of its own, as @align(4096) asked; and what
// @export named is a global symbol of the kernel.
func checkPlacement(t *testing.T, kernel, table string) {
	t.Helper()
	f, err := elf.Open(kernel)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]elf.Symbol{}
	for _, s := range syms {
		found[s.Name] = s
	}
	for _, name := range []string{"uart_init", "uart_putc", "initrd_base", "initrd_len", table} {
		s, ok := found[name]
		if !ok {
			t.Errorf("the kernel has no symbol %s", name)
			continue
		}
		if elf.ST_BIND(s.Info) != elf.STB_GLOBAL {
			t.Errorf("%s is not a global symbol: @export makes one", name)
		}
	}
	if s, ok := found["uart_init"]; ok {
		if int(s.Section) >= len(f.Sections) || f.Sections[s.Section].Name != ".text.boot" {
			t.Errorf("uart_init is not in .text.boot, where @section put it")
		}
	}
	if s, ok := found[table]; ok && s.Value%4096 != 0 {
		t.Errorf("%s is at %#x, not on a page as @align(4096) asked", table, s.Value)
	}
}
