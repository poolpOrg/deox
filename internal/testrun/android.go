package testrun

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
)

// runAndroid builds the package's tests for an android target with the
// NDK's clang (Options.CC, Options.CFlags carrying --target) and runs
// each in a process of its own on the device or emulator adb reaches,
// as Go's go_android_exec does: the binary and the package's directory
// are pushed under /data/local/tmp, each test runs in that copy of the
// directory with a scratch $TMPDIR, and the copy is removed after.
func runAndroid(opts Options, dir string, info *checker.Info, out io.Writer) (*Result, error) {
	if len(info.Tests) == 0 {
		fmt.Fprintf(out, "no tests in %s\n", dir)
		return &Result{}, nil
	}
	if (opts.Backend != "" && opts.Backend != "c") || opts.Cover || opts.Bench || opts.Sched != nil {
		return nil, fmt.Errorf("tests for %s are built by the C backend, without -cover, -bench or -sched", opts.Target)
	}
	adb := os.Getenv("DEOX_ADB")
	if adb == "" {
		adb = "adb"
		if home := os.Getenv("ANDROID_HOME"); home != "" {
			if p := filepath.Join(home, "platform-tools", "adb"); fileExists(p) {
				adb = p
			}
		}
	}
	if _, err := exec.LookPath(adb); err != nil {
		return nil, fmt.Errorf("the tests for %s run through adb, on a device or an emulator, and there is no adb (set $DEOX_ADB, or $ANDROID_HOME to the SDK that has platform-tools): %v", opts.Target, err)
	}
	c, err := cgen.GenerateTests(info)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "deox-androidtest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	h, rt := cgen.Runtime()
	for name, content := range map[string]string{"deox.h": h, "deox.c": rt, "prog.c": c} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
			return nil, err
		}
	}
	bin := filepath.Join(tmp, "test")
	args := append(append([]string{}, opts.CFlags...), "-std=gnu11", "-O1", "-fno-omit-frame-pointer", "-DDX_FRAME_POINTERS")
	args = append(args, opts.Target.ThreadFlags()...)
	args = append(args, opts.Target.CFlags()...)
	args = append(args, "-Wno-unused", "-Wno-parentheses-equality", "-o", bin, filepath.Join(tmp, "prog.c"), filepath.Join(tmp, "deox.c"), "-I", tmp, "-lm")
	for _, l := range cgen.Links(info) {
		if l != "m" {
			args = append(args, "-l"+l)
		}
	}
	args = append(args, opts.Target.LDFlags()...)
	if ccOut, err := exec.Command(opts.CC, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("C compilation failed:\n%s", ccOut)
	}
	var id [6]byte
	rand.Read(id[:])
	remote := "/data/local/tmp/deox-test-" + hex.EncodeToString(id[:])
	shell := func(ctx context.Context, cmd string) ([]byte, error) {
		return exec.CommandContext(ctx, adb, "shell", cmd).CombinedOutput()
	}
	bg := context.Background()
	if msg, err := shell(bg, "mkdir -p "+remote+"/tmp"); err != nil {
		return nil, fmt.Errorf("adb shell: %v\n%s", err, msg)
	}
	defer shell(bg, "rm -rf "+remote)
	abs, _ := filepath.Abs(dir)
	for _, push := range [][2]string{{bin, remote + "/test"}, {abs, remote + "/pkg"}} {
		if msg, err := exec.Command(adb, "push", push[0], push[1]).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("adb push %s: %v\n%s", push[0], err, msg)
		}
	}
	list, err := shell(bg, remote+"/test --list")
	if err != nil {
		return nil, fmt.Errorf("listing tests: %v\n%s", err, list)
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	res := &Result{}
	for _, name := range strings.Fields(string(list)) {
		res.Names = append(res.Names, name)
		start := time.Now()
		ctx, cancel := context.WithTimeout(bg, timeout)
		// The test's own scratch directory, emptied before it runs.
		scratch := remote + "/tmp/" + name
		output, runErr := shell(ctx, fmt.Sprintf("mkdir -p %s && cd %s/pkg && TMPDIR=%s %s/test --run %s", scratch, remote, scratch, remote, name))
		cancel()
		elapsed := time.Since(start).Round(time.Millisecond)
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (timed out after %s)\n", name, timeout)
		case runErr != nil:
			res.Failed++
			fmt.Fprintf(out, "FAIL %s (%s)\n", name, elapsed)
		default:
			res.Passed++
			fmt.Fprintf(out, "ok   %s (%s)\n", name, elapsed)
		}
		if runErr != nil || opts.Verbose {
			for _, line := range strings.Split(strings.TrimRight(string(bytes.ReplaceAll(output, []byte("\r\n"), []byte("\n"))), "\n"), "\n") {
				if line != "" {
					fmt.Fprintf(out, "     %s\n", line)
				}
			}
		}
	}
	if res.Failed > 0 {
		fmt.Fprintf(out, "FAIL: %d passed, %d failed\n", res.Passed, res.Failed)
	} else {
		fmt.Fprintf(out, "ok: %d passed\n", res.Passed)
	}
	return res, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
