package main

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestBootWithoutMMU: the arm64 boot kernel's mmu_on turns the MMU on,
// without which RAM is Device memory and an unaligned access faults
// (docs/freestanding.md, #2374). TestBoot's kernel is copied with the
// one line of mmu_on that sets SCTLR_EL1.M left out, so the MMU stays
// off and nothing else changes, and booted on qemu's virt machine,
// whose exceptions qemu logs (-d int): its first is a data abort whose
// ESR says an alignment fault (DFSC 0b100001), and the serial port has
// said nothing. On both backends the compiled main's first wide access
// faults: a pair of 16-byte stores, or a 16-byte load, at an address
// aligned to 8, which Device memory takes as unaligned. TestBoot boots
// the same kernel with the MMU on.
func TestBootWithoutMMU(t *testing.T) {
	slow(t, "builds the arm64 kernel twice and boots it under qemu")
	for _, tool := range []string{"clang", "ld.lld", "qemu-system-aarch64"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	probe := exec.Command("clang", "--target=aarch64-none-elf", "-ffreestanding", "-c", "-o", os.DevNull, "-x", "c", "-")
	probe.Stdin = strings.NewReader("int x;\n")
	if probe.Run() != nil {
		t.Skip("this clang has no backend for arm64")
	}
	// The kernel's sources, copied, with the MMU's enable left out.
	src, _ := filepath.Abs("testdata/freestanding/boot")
	boot := filepath.Join(t.TempDir(), "boot")
	if err := os.CopyFS(boot, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(boot, "kernel", "boot_arm64.dx")
	text, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	const enable = "\"orr {s}, {s}, #(1 << 0)\"   // M\n"
	if n := strings.Count(string(text), enable); n != 1 {
		t.Fatalf("boot_arm64.dx has %d lines that set SCTLR_EL1.M, want 1:\n%s", n, enable)
	}
	lines := strings.Split(string(text), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l)+"\n" == enable {
			lines = append(lines[:i], lines[i+1:]...)
			break
		}
	}
	if err := os.WriteFile(entry, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}

	cache := t.TempDir()
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			obj := filepath.Join(dir, "kernel.o")
			if out, errs, code := cli(t, cache, dir, "", "build", "-backend="+backend, "-target", "none/arm64", "-o", obj, filepath.Join(boot, "kernel")); code != 0 {
				t.Fatalf("deox build -backend=%s -target none/arm64: exit %d\n%s%s", backend, code, out, errs)
			}
			hostObj, kernel := filepath.Join(dir, "host.o"), filepath.Join(dir, "kernel.elf")
			for _, args := range [][]string{
				{"clang", "--target=aarch64-none-elf", "-std=gnu11", "-O1", "-ffreestanding", "-nostdlib", "-fno-pic", "-fno-stack-protector", "-mgeneral-regs-only", "-c", filepath.Join(boot, "host.c"), "-o", hostObj},
				{"ld.lld", "-nostdlib", "-static", "-T", filepath.Join(boot, "link_arm64.ld"), "-o", kernel, hostObj, obj},
			} {
				if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
				}
			}
			// An initrd of four bytes, its length first, as the host
			// reads it: not empty, which the host refuses before main,
			// and never read, as main faults first.
			blob := filepath.Join(dir, "initrd.bin")
			if err := os.WriteFile(blob, []byte{4, 0, 0, 0, 0, 0, 0, 0, 'd', 'e', 'o', 'x'}, 0o644); err != nil {
				t.Fatal(err)
			}
			// qemu writes its -d log to its standard error when no -D
			// names a file, and the test reads it there, through a pipe:
			// nothing is written to the disk. The faulting kernel has no
			// handler for it yet and goes on taking exceptions, a few
			// lines each, megabytes a second; the test keeps only the
			// lines of the exception it is reading and the first 64 KiB
			// for a failure's message, and kills qemu as soon as it has
			// the first exception that is not a semihosting call (16,
			// which the host's output may be). A booted kernel takes a
			// second or two to fault, and qemu runs no longer than that
			// and the kill, or 20 s at most. A kernel that does not fault
			// ends, and qemu with it, which ends the read too.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var serial strings.Builder
			cmd := exec.CommandContext(ctx, "qemu-system-aarch64", "-m", "128", "-display", "none", "-serial", "stdio", "-monitor", "none", "-no-reboot",
				"-M", "virt", "-cpu", "cortex-a57", "-semihosting-config", "enable=on,target=native",
				"-kernel", kernel, "-device", "loader,file="+blob+",addr=0x44000000,force-raw=on", "-d", "int")
			cmd.Stdout = &serial
			stderr, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			taking := regexp.MustCompile(`^Taking exception (\d+) \[([^\]]+)\]`)
			withESR := regexp.MustCompile(`^\.\.\.with ESR 0x[0-9a-f]+/0x([0-9a-f]+)$`)
			var head strings.Builder
			var m []string // the exception: its number, its name, its ESR
			var cur []string
			lines := bufio.NewScanner(stderr)
			for m == nil && lines.Scan() {
				line := lines.Text()
				if head.Len() < 64<<10 {
					head.WriteString(line + "\n")
				}
				if e := taking.FindStringSubmatch(line); e != nil {
					cur = e[1:]
				} else if e := withESR.FindStringSubmatch(line); e != nil && cur != nil && cur[0] != "16" {
					m = append(cur, e[1])
				}
			}
			cmd.Process.Kill()
			io.Copy(io.Discard, stderr)
			cmd.Wait()
			if m == nil {
				t.Fatalf("no data abort with the MMU off before qemu ended or 20 s passed; the serial port said:\n%s\nthe head of qemu's log:\n%s", serial.String(), head.String())
			}
			esr, _ := strconv.ParseUint(m[2], 16, 64)
			if ec, dfsc := esr>>26, esr&0x3f; m[0] != "4" || ec != 0x25 || dfsc != 0x21 {
				t.Errorf("the first exception is %s (%s), ESR %#x: class %#x, status %#x; want a data abort at EL1 (0x25) for an alignment fault (0x21)", m[1], m[0], esr, ec, dfsc)
			}
			if strings.Contains(serial.String(), "initrd:") {
				t.Errorf("the kernel printed before it faulted:\n%s", serial.String())
			}
		})
	}
}
