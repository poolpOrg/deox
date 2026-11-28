package cgen

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// archiveTool compiles testdata/archive.dx, the command the tests below
// drive: std/archive/tar, std/archive/zip, std/compress/zstd, std/compress/lz4, std/compress/xz and std/compress/bzip2 from
// the command line.
func archiveTool(t *testing.T) string {
	t.Helper()
	needCC(t)
	src, err := os.ReadFile("testdata/archive.dx")
	if err != nil {
		t.Fatal(err)
	}
	return compile(t, "archive.dx", src)
}

// have returns the path of a tool, or "" when it is not installed.
func have(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// output runs a command and returns what it wrote, with stderr in the
// error when it fails.
func output(name string, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, stderr.String())
	}
	return out, nil
}

// archiveInputs adds, to the inputs of the DEFLATE tests, sizes on both
// sides of the block boundaries of the formats: 64 KiB, 128 KiB, 1 MiB.
func archiveInputs(t *testing.T) map[string][]byte {
	t.Helper()
	inputs := compressInputs(t)
	text := inputs["text"]
	for _, n := range []int{65535, 65536, 65537, 131071, 131072, 131073, 1 << 20, 1<<20 + 1} {
		inputs[fmt.Sprintf("size-%d", n)] = bytes.Repeat(text, n/len(text)+1)[:n]
	}
	return inputs
}

// packer is one way a reference tool compresses a file for a format of
// ours to read back.
type packer struct {
	format string
	tool   string
	args   []string
}

const pyLzma = `import lzma, sys
kind, data = sys.argv[1], open(sys.argv[2], "rb").read()
if kind == "alone":
    out = lzma.compress(data, format=lzma.FORMAT_ALONE, preset=1)
elif kind == "bcj":
    out = lzma.compress(data, check=lzma.CHECK_SHA256, filters=[{"id": lzma.FILTER_X86}, {"id": lzma.FILTER_DELTA, "dist": 3}, {"id": lzma.FILTER_LZMA2, "preset": 1}])
else:
    out = lzma.compress(data, check=lzma.CHECK_CRC32, preset=2)
sys.stdout.buffer.write(out)
`

const pyBz2 = `import bz2, sys
sys.stdout.buffer.write(bz2.compress(open(sys.argv[1], "rb").read(), 3))
`

// packers lists what is installed: the commands at several levels and
// option sets, and Python's lzma and bz2 modules.
func packers() []packer {
	var all []packer
	add := func(format, tool string, sets ...string) {
		p := have(tool)
		if p == "" {
			return
		}
		for _, set := range sets {
			all = append(all, packer{format, p, append(strings.Fields(set), "-c")})
		}
	}
	add("zstd", "zstd", "-q -1", "-q -3", "-q -19", "-q --long=27 -3", "-q --ultra -22", "-q --no-check -3", "-q -B4096 -5")
	add("xz", "xz", "-0", "-6", "-9e", "--check=crc32 -1", "--check=sha256 -1", "--check=none -1", "--x86 --lzma2=preset=1", "--arm64 --lzma2=preset=1", "--delta=dist=4 --lzma2=preset=1", "--block-size=50000 -1")
	add("lzma", "xz", "--format=lzma -1", "--format=lzma -6")
	add("lz4", "lz4", "-q -1", "-q -9", "-q -BD", "-q -B4", "-q -B5 -BX", "-q -B6", "-q -B7 -BD", "-q -l")
	add("bzip2", "bzip2", "-1", "-9")
	if py := have("python3"); py != "" {
		if exec.Command(py, "-I", "-c", "import lzma, bz2").Run() == nil {
			all = append(all,
				packer{"xz", py, []string{"-I", "-c", pyLzma, "xz"}},
				packer{"xz", py, []string{"-I", "-c", pyLzma, "bcj"}},
				packer{"lzma", py, []string{"-I", "-c", pyLzma, "alone"}},
				packer{"bzip2", py, []string{"-I", "-c", pyBz2}})
		}
	}
	return all
}

// TestArchiveCompression checks std/compress/zstd, std/compress/lz4, std/compress/xz and std/compress/bzip2
// against the system's tools in both directions: what each tool writes,
// at several levels and with the options that change the format, is read
// here in one call and through the Reader; what std/compress/zstd and std/compress/lz4
// write, in one call and through the Writer, is read by the tool. Each
// tool's half is skipped when the tool is absent.
func TestArchiveCompression(t *testing.T) {
	slow(t, "compares the compressors with the system's tools")
	t.Parallel()
	bin := archiveTool(t)
	dir := t.TempDir()
	all := packers()
	if len(all) == 0 {
		t.Skip("none of zstd, xz, lz4, bzip2 or python3 is installed")
	}
	// What each of our writers is read back by: LEVEL IN, then the
	// tool's arguments to decompress to standard output.
	unpackers := map[string][]string{}
	if p := have("zstd"); p != "" {
		unpackers["zstd"] = []string{p, "-q", "-d", "-c"}
	}
	if p := have("lz4"); p != "" {
		unpackers["lz4"] = []string{p, "-q", "-d", "-c"}
	}
	levels := map[string][]string{"zstd": {"1", "3", "5", "9"}, "lz4": {"4", "7", "14", "105"}}
	for name, data := range archiveInputs(t) {
		t.Run(name, func(t *testing.T) {
			in := filepath.Join(dir, name+".in")
			packed := filepath.Join(dir, name+".packed")
			out := filepath.Join(dir, name+".out")
			if err := os.WriteFile(in, data, 0o644); err != nil {
				t.Fatal(err)
			}
			for _, p := range all {
				what := fmt.Sprintf("%s %s", filepath.Base(p.tool), strings.Join(p.args[:len(p.args)-1], " "))
				if strings.HasPrefix(what, "python3") {
					what = "python3 " + p.format + " " + p.args[len(p.args)-1]
				}
				made, err := output(p.tool, append(append([]string{}, p.args...), in)...)
				if err != nil && strings.Contains(err.Error(), "dstMaxSize_tooSmall") {
					// lz4 1.9.4 cannot compress some inputs just under its
					// own block size; nothing of ours is in question.
					t.Logf("%s: the tool itself fails on this input: %v", what, err)
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				if err := os.WriteFile(packed, made, 0o644); err != nil {
					t.Fatal(err)
				}
				for _, mode := range []string{"unpack", "stream"} {
					if msg, err := exec.Command(bin, mode, p.format, packed, out).CombinedOutput(); err != nil {
						t.Errorf("%s, %s: %v: %s", what, mode, err, msg)
						continue
					}
					got, err := os.ReadFile(out)
					if err != nil || !bytes.Equal(got, data) {
						t.Errorf("%s, %s: %d bytes came back, not the %d that went in (%v)", what, mode, len(got), len(data), err)
					}
				}
			}
			for format, back := range unpackers {
				for _, level := range levels[format] {
					for _, mode := range []string{"pack", "packs"} {
						what := fmt.Sprintf("%s %s at %s", mode, format, level)
						if msg, err := exec.Command(bin, mode, format, level, in, packed).CombinedOutput(); err != nil {
							t.Errorf("%s: %v: %s", what, err, msg)
							continue
						}
						got, err := output(back[0], append(append([]string{}, back[1:]...), packed)...)
						if err != nil {
							t.Errorf("%s, read by %s: %v", what, filepath.Base(back[0]), err)
						} else if !bytes.Equal(got, data) {
							t.Errorf("%s, read by %s: %d bytes came back, not the %d that went in", what, filepath.Base(back[0]), len(got), len(data))
						}
					}
				}
			}
		})
	}
}

// TestArchiveDictionary reads zstd frames that need a dictionary: one
// of raw content, and one trained by zstd when it can train on the
// samples.
func TestArchiveDictionary(t *testing.T) {
	slow(t, "compares dictionaries with zstd")
	t.Parallel()
	zstd := have("zstd")
	if zstd == "" {
		t.Skip("zstd is not installed")
	}
	bin := archiveTool(t)
	dir := t.TempDir()
	spec, err := os.ReadFile("../../SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "in")
	out := filepath.Join(dir, "out")
	packed := filepath.Join(dir, "packed.zst")
	raw := filepath.Join(dir, "raw.dict")
	if err := os.WriteFile(in, spec[20000:60000], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(raw, spec[:20000], 0o644); err != nil {
		t.Fatal(err)
	}
	dicts := []string{raw}
	// Samples of two kilobytes each for the trainer.
	var samples []string
	for i := 0; (i+1)*2000 <= len(spec); i++ {
		p := filepath.Join(dir, fmt.Sprintf("sample-%03d", i))
		if err := os.WriteFile(p, spec[i*2000:(i+1)*2000], 0o644); err != nil {
			t.Fatal(err)
		}
		samples = append(samples, p)
	}
	trained := filepath.Join(dir, "trained.dict")
	if _, err := output(zstd, append([]string{"-q", "--train", "--maxdict=16384", "-o", trained}, samples...)...); err == nil {
		dicts = append(dicts, trained)
	} else {
		t.Logf("zstd --train failed, testing the raw dictionary only: %v", err)
	}
	for _, d := range dicts {
		for _, level := range []string{"-3", "-19"} {
			if _, err := output(zstd, "-q", "-f", level, "-D", d, in, "-o", packed); err != nil {
				t.Fatal(err)
			}
			what := fmt.Sprintf("zstd %s -D %s", level, filepath.Base(d))
			if msg, err := exec.Command(bin, "unpack", "zstd", packed, out, "1000000", d).CombinedOutput(); err != nil {
				t.Errorf("%s: %v: %s", what, err, msg)
				continue
			}
			if got, _ := os.ReadFile(out); !bytes.Equal(got, spec[20000:60000]) {
				t.Errorf("%s: %d bytes came back, not 40000", what, len(got))
			}
			// Without the dictionary the frame is refused, not misread.
			msg, err := exec.Command(bin, "unpack", "zstd", packed, out).CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.HasPrefix(string(msg), "archive: zstd: ") {
				t.Errorf("%s read without it: want exit 1 with a zstd error, got %v: %s", what, err, msg)
			}
		}
	}
}

// TestArchiveBombs gives each decoder a hundred megabytes of zeros in a
// few kilobytes: with room for them it returns them, in one call and
// through the Reader, and with a cap of a megabyte it stops with an
// error that says so.
func TestArchiveBombs(t *testing.T) {
	slow(t, "unpacks archives of a hundred mebibytes")
	bin := archiveTool(t)
	dir := t.TempDir()
	const n = 100 << 20
	zeros := filepath.Join(dir, "zeros")
	f, err := os.Create(zeros)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(n); err != nil {
		t.Fatal(err)
	}
	f.Close()
	allZero := func(path string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		buf := make([]byte, 1<<20)
		total := 0
		for {
			k, err := f.Read(buf)
			for _, b := range buf[:k] {
				if b != 0 {
					return fmt.Errorf("a byte that is not zero near %d", total)
				}
			}
			total += k
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
		}
		if total != n {
			return fmt.Errorf("%d bytes, not %d", total, n)
		}
		return nil
	}
	tried := 0
	for _, p := range []packer{{"zstd", have("zstd"), []string{"-q", "-3", "-c"}}, {"xz", have("xz"), []string{"-0", "-c"}}, {"lz4", have("lz4"), []string{"-q", "-1", "-c"}}, {"bzip2", have("bzip2"), []string{"-9", "-c"}}} {
		if p.tool == "" {
			continue
		}
		tried++
		t.Run(p.format, func(t *testing.T) {
			made, err := output(p.tool, append(append([]string{}, p.args...), zeros)...)
			if err != nil {
				t.Fatal(err)
			}
			packed := filepath.Join(dir, "zeros."+p.format)
			out := filepath.Join(dir, "out."+p.format)
			if err := os.WriteFile(packed, made, 0o644); err != nil {
				t.Fatal(err)
			}
			t.Logf("%d bytes hold %d zeros", len(made), n)
			for _, mode := range [][]string{{"unpack", p.format, packed, out, fmt.Sprint(n)}, {"stream", p.format, packed, out}} {
				if msg, err := exec.Command(bin, mode...).CombinedOutput(); err != nil {
					t.Errorf("%s: %v: %s", mode[0], err, msg)
				} else if err := allZero(out); err != nil {
					t.Errorf("%s: %v", mode[0], err)
				}
			}
			msg, err := exec.Command(bin, "unpack", p.format, packed, out, "1000000").CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(msg), "the output passes the limit of 1000000 bytes") {
				t.Errorf("with a cap of 1000000: want exit 1 and the limit named, got %v: %s", err, msg)
			}
		})
	}
	if tried == 0 {
		t.Skip("none of zstd, xz, lz4 or bzip2 is installed")
	}
}

// tarListing lists a tar archive with Go's archive/tar in the format of
// `archive tar-list`: a line for each member, "error" where reading
// stops.
func tarListing(path string) string {
	var sb strings.Builder
	f, err := os.Open(path)
	if err != nil {
		return "error\n"
	}
	defer f.Close()
	kind := func(flag byte) string {
		switch flag {
		case '0', 0, '7', 'S':
			return "-"
		case '5':
			return "d"
		case '2':
			return "l"
		case '1':
			return "h"
		case '3':
			return "c"
		case '4':
			return "b"
		case '6':
			return "p"
		}
		return "?"
	}
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if err == io.EOF {
			return sb.String()
		}
		if err != nil {
			return sb.String() + "error\n"
		}
		sum := crc32.NewIEEE()
		n, err := io.Copy(sum, io.LimitReader(r, 64<<20))
		link := ""
		if h.Linkname != "" {
			link = " -> " + h.Linkname
		}
		fmt.Fprintf(&sb, "%s %o %d %d %d %d %s%s read=%d crc=%08x\n", kind(h.Typeflag), h.Mode&0o7777, h.Uid, h.Gid, h.Size, h.ModTime.Unix(), h.Name, link, n, sum.Sum32())
		if err != nil {
			return sb.String() + "error\n"
		}
	}
}

// zipListing lists a zip archive with Go's archive/zip in the format of
// `archive zip-list`.
func zipListing(path string) string {
	var sb strings.Builder
	r, err := zip.OpenReader(path)
	if err != nil {
		return "error\n"
	}
	defer r.Close()
	for _, f := range r.File {
		line := fmt.Sprintf("%s %d %d %d", f.Name, f.Method, f.UncompressedSize64, f.CompressedSize64)
		rc, err := f.Open()
		if err != nil {
			sb.WriteString(line + " unreadable\n")
			continue
		}
		sum := crc32.NewIEEE()
		_, err = io.Copy(sum, rc)
		rc.Close()
		if err != nil {
			sb.WriteString(line + " unreadable\n")
			continue
		}
		fmt.Fprintf(&sb, "%s crc=%08x\n", line, sum.Sum32())
	}
	return sb.String()
}

// TestArchiveSuite reads the archives under testdata/archives, which are
// Go's own test archives for archive/tar and archive/zip (see the README
// there), and requires the listing std/archive/tar and std/archive/zip give of each to
// be the one Go's packages give: every member, its fields and the CRC-32
// of its content, or an error at the same place.
func TestArchiveSuite(t *testing.T) {
	slow(t, "compares the archivers with the system's tools")
	t.Parallel()
	bin := archiveTool(t)
	names, err := filepath.Glob("testdata/archives/*")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, path := range names {
		var want string
		var mode string
		switch filepath.Ext(path) {
		case ".tar":
			want, mode = tarListing(path), "tar-list"
		case ".zip":
			want, mode = zipListing(path), "zip-list"
		default:
			continue
		}
		checked++
		got, err := output(bin, mode, path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if string(got) != want {
			t.Errorf("%s: listed here as\n%sand by Go as\n%s", path, got, want)
		}
	}
	if checked < 20 {
		t.Errorf("only %d archives under testdata/archives", checked)
	}
}

// tree describes a directory for comparison: every path below it with
// its kind, permission bits, modification time in seconds and content,
// and where each symbolic link points. Directory times are left out:
// extracting into a directory moves them on some systems before they
// are restored, and the tools differ on whether they restore them.
// composed is a file name with each letter and the combining accent
// after it written as the one character the pair stands for. macOS's
// tools extract a name decomposed (e and a combining acute for é), and
// the tree archived was written composed: the two are one name, and
// are compared as one. Only the accents sourceTree uses are known.
var composed = strings.NewReplacer(
	"a\u0301", "á", "e\u0301", "é", "i\u0301", "í", "o\u0301", "ó", "u\u0301", "ú",
	"a\u0308", "ä", "e\u0308", "ë", "i\u0308", "ï", "o\u0308", "ö", "u\u0308", "ü",
)

func tree(t *testing.T, root string, times bool) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = composed.Replace(rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			lines = append(lines, fmt.Sprintf("l %s -> %s", rel, composed.Replace(target)))
		case info.IsDir():
			lines = append(lines, fmt.Sprintf("d %o %s", info.Mode().Perm(), rel))
		default:
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			when := int64(0)
			if times {
				when = info.ModTime().Unix()
			}
			lines = append(lines, fmt.Sprintf("- %o %d %s %d %08x", info.Mode().Perm(), when, rel, len(data), crc32.ChecksumIEEE(data)))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

// sourceTree makes the directory the tar and zip tests archive: files
// of several sizes and modes, an empty one, names in UTF-8, a name over
// 100 bytes and a path over 256, directories, and symbolic links to a
// file, to a directory, upwards and to nothing.
func sourceTree(t *testing.T, root string) {
	t.Helper()
	spec, err := os.ReadFile("../../SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	deep := "deep/" + strings.Repeat("a-directory-with-a-long-name/", 9)
	files := map[string][]byte{
		"hello.txt":                       []byte("hello, archive\n"),
		"empty":                           {},
		"sub/spec.md":                     spec,
		"sub/run.sh":                      []byte("#!/bin/sh\necho ran\n"),
		"sub/café-ü.txt":                  []byte("names in UTF-8\n"),
		"sub/" + strings.Repeat("n", 130): []byte("a name over a hundred bytes\n"),
		deep + "leaf":                     []byte("a path over 256 bytes\n"),
		"sub/block":                       bytes.Repeat([]byte("x"), 512),
		"sub/every":                       bytes.Repeat([]byte{0, 1, 2, 253, 254, 255}, 1000),
	}
	for name, data := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"greeting": "hello.txt", "shortcut": "sub", "sub/up": "../empty", "dangling": "nowhere"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, mode := range map[string]os.FileMode{"sub/run.sh": 0o750, "empty": 0o600, "hello.txt": 0o640, "sub": 0o755, "deep": 0o700} {
		if err := os.Chmod(filepath.Join(root, name), mode); err != nil {
			t.Fatal(err)
		}
	}
}

const pyTar = `import sys, tarfile
src, fmt, out = sys.argv[1:4]
with tarfile.open(out, "w", format={"pax": tarfile.PAX_FORMAT, "gnu": tarfile.GNU_FORMAT}[fmt]) as t:
    t.add(src, arcname=".")
    for name, typ in (("dev-null", tarfile.CHRTYPE), ("dev-sda", tarfile.BLKTYPE), ("pipe", tarfile.FIFOTYPE)):
        i = tarfile.TarInfo(name)
        i.type = typ
        i.devmajor, i.devminor = 1, 3
        t.addfile(i)
    i = tarfile.TarInfo("hard")
    i.type = tarfile.LNKTYPE
    i.linkname = "./hello.txt"
    t.addfile(i)
`

const pyUntar = `import sys, tarfile
with tarfile.open(sys.argv[1]) as t:
    t.extractall(sys.argv[2], filter="fully_trusted")
`

// TestArchiveTar checks std/archive/tar against GNU tar, bsdtar, Python's
// tarfile and Go's archive/tar: an archive each of them writes of the
// same tree, in every format it has, is listed here as Go lists it and
// extracted here to the same tree; and the archive tar.create writes is
// read back by each of them. Sparse members, hard links, devices and
// pipes come from the tools that can write them.
func TestArchiveTar(t *testing.T) {
	slow(t, "compares tar with the system's")
	t.Parallel()
	bin := archiveTool(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	sourceTree(t, src)
	want := tree(t, src, true)
	gnu := have("tar")
	if gnu != "" {
		if v, _ := output(gnu, "--version"); !bytes.Contains(v, []byte("GNU tar")) {
			gnu = ""
		}
	}
	bsd := have("bsdtar")
	py := have("python3")
	// Each archive, the tool that made it, and whether it holds what
	// extraction here does not make (devices, pipes), which is then
	// reported and left out.
	type made struct {
		name   string
		path   string
		extras int
	}
	var archives []made
	// mk runs a tool with the archive's path between two lists of
	// arguments.
	mk := func(name string, extras int, tool string, before, after []string) {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".tar")
		cmd := exec.Command(tool, append(append(append([]string{}, before...), path), after...)...)
		// Names in UTF-8 need a locale that has them, for bsdtar. And
		// macOS's bsdtar writes a file's extended attributes (the
		// system adds some to every file it sees made) as a ._ file of
		// its own beside it unless told not to.
		cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8", "COPYFILE_DISABLE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
			return
		}
		archives = append(archives, made{name, path, extras})
	}
	if gnu != "" {
		for _, format := range []string{"gnu", "pax", "posix"} {
			mk("GNU tar "+format, 0, gnu, []string{"--format=" + format, "-C", src, "-cf"}, []string{"."})
		}
	}
	if bsd != "" {
		for _, format := range []string{"pax", "gnutar"} {
			mk("bsdtar "+format, 0, bsd, []string{"-c", "--format=" + format, "-C", src, "-f"}, []string{"."})
		}
	}
	if py != "" {
		for _, format := range []string{"pax", "gnu"} {
			mk("tarfile "+format, 3, py, []string{"-I", "-c", pyTar, src, format}, nil)
		}
	}
	for _, a := range archives {
		t.Run(a.name, func(t *testing.T) {
			listed, err := output(bin, "tar-list", a.path)
			if err != nil {
				t.Fatal(err)
			}
			if wantList := tarListing(a.path); string(listed) != wantList {
				t.Errorf("listed here as\n%sand by Go as\n%s", listed, wantList)
			}
			dest := filepath.Join(dir, "out-"+filepath.Base(a.path))
			report, err := output(bin, "tar-extract", a.path, dest)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(report)), "\n")
			if len(lines)-1 != a.extras {
				t.Errorf("%d members were refused, not %d:\n%s", len(lines)-1, a.extras, report)
			}
			got := tree(t, dest, true)
			if a.extras > 0 {
				// The hard link the script adds is a file here.
				got = strings.Join(strings.FieldsFunc(got, func(r rune) bool { return r == '\n' }), "\n") + "\n"
				var kept []string
				for _, l := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
					if !strings.Contains(l, " hard ") {
						kept = append(kept, l)
					}
				}
				got = strings.Join(kept, "\n") + "\n"
				if a, b := mustRead(t, filepath.Join(dest, "hard")), mustRead(t, filepath.Join(dest, "hello.txt")); !bytes.Equal(a, b) {
					t.Errorf("the hard link holds %q, not what hello.txt does", a)
				}
			}
			if got != want {
				t.Errorf("the tree extracted here is\n%sand the tree archived was\n%s", got, want)
			}
		})
	}
	// Sparse members, old style and the three PAX styles: a megabyte of
	// content that is mostly a hole.
	if gnu != "" {
		sparse := filepath.Join(dir, "sparse.bin")
		data := make([]byte, 3<<20)
		copy(data, "start")
		copy(data[1<<20:], "middle")
		// Written around its holes, so that the file system has them.
		f, err := os.Create(sparse)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt([]byte("start"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt([]byte("middle"), 1<<20); err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(3 << 20); err != nil {
			t.Fatal(err)
		}
		f.Close()
		for _, opts := range [][]string{{"--format=gnu"}, {"--format=pax"}, {"--format=pax", "--sparse-version=0.1"}, {"--format=pax", "--sparse-version=0.0"}} {
			path := filepath.Join(dir, "sparse.tar")
			if _, err := output(gnu, append(append([]string{"--sparse"}, opts...), "-C", dir, "-cf", path, "sparse.bin")...); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(dir, "sparse-out")
			os.RemoveAll(dest)
			if _, err := output(bin, "tar-extract", path, dest); err != nil {
				t.Errorf("sparse %v: %v", opts, err)
				continue
			}
			if got := mustRead(t, filepath.Join(dest, "sparse.bin")); !bytes.Equal(got, data) {
				t.Errorf("sparse %v: %d bytes came back, not the %d archived", opts, len(got), len(data))
			}
			if info, _ := os.Stat(path); info != nil && info.Size() > 100000 {
				// A file system without holes: the member was read as
				// an ordinary one, which the comparison above covers.
				t.Logf("sparse %v: the archive is %d bytes, so tar did not store it sparse here", opts, info.Size())
			}
		}
	}
	// What tar.create writes, read by the others.
	ours := filepath.Join(dir, "ours.tar")
	if _, err := output(bin, "tar-create", ours, src); err != nil {
		t.Fatal(err)
	}
	if listed, _ := output(bin, "tar-list", ours); string(listed) != tarListing(ours) {
		t.Errorf("ours.tar is listed here as\n%sand by Go as\n%s", listed, tarListing(ours))
	}
	readers := map[string][]string{}
	if gnu != "" {
		readers["GNU tar"] = []string{gnu, "-xf", ours, "-C"}
	}
	if bsd != "" {
		readers["bsdtar"] = []string{bsd, "-xf", ours, "-C"}
	}
	if py != "" {
		readers["tarfile"] = []string{py, "-I", "-c", pyUntar, ours}
	}
	for name, args := range readers {
		dest := filepath.Join(dir, "back-"+strings.ReplaceAll(name, " ", "-"))
		if err := os.Mkdir(dest, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(args[0], append(args[1:], dest)...)
		cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s reading ours.tar: %v\n%s", name, err, out)
			continue
		}
		if got := tree(t, dest, true); got != want {
			t.Errorf("%s extracted ours.tar as\n%sand the tree archived was\n%s", name, got, want)
		}
	}
	if len(archives) == 0 && len(readers) == 0 {
		t.Log("no tar tool is installed: std/archive/tar was checked against Go's archive/tar only")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("reading %s: %v", path, err)
	}
	return data
}

const pyZip = `import os, sys, zipfile
src, out = sys.argv[1:3]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for root, dirs, files in os.walk(src):
        for n in sorted(dirs + files):
            p = os.path.join(root, n)
            if os.path.islink(p):
                continue
            z.write(p, os.path.relpath(p, src))
    with z.open(zipfile.ZipInfo("forced-zip64"), "w", force_zip64=True) as f:
        f.write(b"sixty-four bit sizes\n")
`

const pyUnzip = `import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as z:
    bad = z.testzip()
    if bad is not None:
        sys.exit("bad member " + bad)
    z.extractall(sys.argv[2])
`

// TestArchiveZip checks std/archive/zip against Info-ZIP's zip and unzip,
// Python's zipfile, bsdtar and Go's archive/zip: archives they write of
// the same tree, stored and deflated, with ZIP64 forced, streamed from
// standard input with a data descriptor, are listed here as Go lists
// them and extracted to the same tree; and what zip.Writer writes, whole
// members and streamed ones, is read back by each of them.
func TestArchiveZip(t *testing.T) {
	slow(t, "compares zip with the system's")
	t.Parallel()
	bin := archiveTool(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	sourceTree(t, src)
	zipTool, unzipTool, bsd, py := have("zip"), have("unzip"), have("bsdtar"), have("python3")
	// What the zip format keeps of a time is two seconds wide without
	// the extended field, so times are compared only where the writer
	// stores that field.
	type made struct {
		name  string
		path  string
		links bool
		times bool
	}
	var archives []made
	if zipTool != "" {
		for _, set := range []string{"-0", "-9", "-fz -6"} {
			path := filepath.Join(dir, "zip"+strings.ReplaceAll(set, " ", "")+".zip")
			cmd := exec.Command(zipTool, append(strings.Fields(set), "-q", "-r", "-y", path, ".")...)
			cmd.Dir = src
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("zip %s: %v\n%s", set, err, out)
			}
			archives = append(archives, made{"zip " + set, path, true, true})
		}
	}
	if py != "" {
		path := filepath.Join(dir, "zipfile.zip")
		if out, err := exec.Command(py, "-I", "-c", pyZip, src, path).CombinedOutput(); err != nil {
			t.Fatalf("zipfile: %v\n%s", err, out)
		}
		archives = append(archives, made{"zipfile", path, false, false})
	}
	// Go's writer streams every member with a data descriptor.
	goZip := filepath.Join(dir, "go.zip")
	{
		f, err := os.Create(goZip)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == src || d.Type()&os.ModeSymlink != 0 {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			h, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			h.Name, _ = filepath.Rel(src, p)
			h.Method = zip.Deflate
			if d.IsDir() {
				h.Name += "/"
				h.Method = zip.Store
			}
			mw, err := w.CreateHeader(h)
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			_, err = mw.Write(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		f.Close()
		archives = append(archives, made{"archive/zip", goZip, false, false})
	}
	want := tree(t, src, true)
	wantLoose := tree(t, src, false)
	for _, a := range archives {
		t.Run(a.name, func(t *testing.T) {
			listed, err := output(bin, "zip-list", a.path)
			if err != nil {
				t.Fatal(err)
			}
			if wantList := zipListing(a.path); string(listed) != wantList {
				t.Errorf("listed here as\n%sand by Go as\n%s", listed, wantList)
			}
			dest := filepath.Join(dir, "out-"+filepath.Base(a.path))
			report, err := output(bin, "zip-extract", a.path, dest)
			if err != nil {
				t.Fatal(err)
			}
			if lines := strings.Split(strings.TrimSpace(string(report)), "\n"); len(lines) != 1 {
				t.Errorf("members were refused:\n%s", report)
			}
			os.Remove(filepath.Join(dest, "forced-zip64"))
			got, wanted := tree(t, dest, a.times), want
			if !a.times {
				wanted = wantLoose
			}
			if !a.links {
				// Python's zipfile follows links instead of storing them.
				var kept []string
				for _, l := range strings.Split(strings.TrimSuffix(wanted, "\n"), "\n") {
					if !strings.HasPrefix(l, "l ") {
						kept = append(kept, l)
					}
				}
				wanted = strings.Join(kept, "\n") + "\n"
			}
			if a.name == "archive/zip" || a.name == "zipfile" {
				// Neither records the modes of directories as they are.
				got, wanted = dropDirModes(got), dropDirModes(wanted)
			}
			if got != wanted {
				t.Errorf("the tree extracted here is\n%sand the tree archived was\n%s", got, wanted)
			}
		})
	}
	// One member streamed from standard input: sizes in a descriptor.
	if zipTool != "" {
		path := filepath.Join(dir, "stdin.zip")
		cmd := exec.Command(zipTool, "-q", "-", "-")
		cmd.Stdin = strings.NewReader(strings.Repeat("streamed in\n", 5000))
		made, err := cmd.Output()
		if err != nil {
			t.Fatalf("zip from standard input: %v", err)
		}
		if err := os.WriteFile(path, made, 0o644); err != nil {
			t.Fatal(err)
		}
		if listed, _ := output(bin, "zip-list", path); string(listed) != zipListing(path) || !strings.Contains(string(listed), " 60000 ") {
			t.Errorf("a zip streamed from standard input is listed here as\n%sand by Go as\n%s", listed, zipListing(path))
		}
	}
	// What zip.Writer writes, whole members and then streamed ones.
	for _, streamed := range []bool{false, true} {
		ours := filepath.Join(dir, fmt.Sprintf("ours-%v.zip", streamed))
		args := []string{"zip-create", ours, src}
		if streamed {
			args = append(args, "stream")
		}
		if _, err := output(bin, args...); err != nil {
			t.Fatal(err)
		}
		if listed, _ := output(bin, "zip-list", ours); string(listed) != zipListing(ours) || strings.Contains(string(listed), "unreadable") || strings.Count(string(listed), "\n") < 20 {
			t.Errorf("%s is listed here as\n%sand by Go as\n%s", filepath.Base(ours), listed, zipListing(ours))
		}
		readers := map[string][]string{}
		if unzipTool != "" {
			readers["unzip"] = []string{unzipTool, "-q", ours, "-d"}
		}
		if bsd != "" {
			readers["bsdtar"] = []string{bsd, "-xf", ours, "-C"}
		}
		if py != "" {
			readers["zipfile"] = []string{py, "-I", "-c", pyUnzip, ours}
		}
		for name, cmdline := range readers {
			dest := filepath.Join(dir, fmt.Sprintf("back-%s-%v", name, streamed))
			if err := os.Mkdir(dest, 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(cmdline[0], append(cmdline[1:], dest)...)
			cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s reading %s: %v\n%s", name, filepath.Base(ours), err, out)
				continue
			}
			got, wanted := tree(t, dest, name == "unzip"), want
			if name != "unzip" {
				wanted = wantLoose
			}
			if name == "zipfile" {
				// Python's zipfile extracts a link as a file that holds
				// its target, and applies no modes.
				got, wanted = namesAndSizes(got, true), namesAndSizes(wanted, true)
			}
			if got != wanted {
				t.Errorf("%s extracted %s as\n%sand the tree archived was\n%s", name, filepath.Base(ours), got, wanted)
			}
		}
	}
}

// dropDirModes blanks the mode of each directory line of a tree.
func dropDirModes(tree string) string {
	lines := strings.Split(strings.TrimSuffix(tree, "\n"), "\n")
	for i, l := range lines {
		if f := strings.SplitN(l, " ", 3); len(f) == 3 && f[0] == "d" {
			lines[i] = "d - " + f[2]
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// namesAndSizes reduces a tree to what every extractor agrees on: the
// regular files with their sizes and CRCs, and the directories.
func namesAndSizes(tree string, dropLinks bool) string {
	var out []string
	for _, l := range strings.Split(strings.TrimSuffix(tree, "\n"), "\n") {
		f := strings.Fields(l)
		switch {
		case len(f) >= 3 && f[0] == "d":
			out = append(out, "d "+strings.Join(f[2:], " "))
		case len(f) >= 6 && f[0] == "-":
			name := strings.Join(f[3:len(f)-2], " ")
			if dropLinks && (name == "greeting" || name == "shortcut" || name == "dangling" || name == "sub/up") {
				continue
			}
			out = append(out, "- "+name+" "+f[len(f)-2]+" "+f[len(f)-1])
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n") + "\n"
}

// rawTar is a tar archive of members whose names std/archive/tar's own Writer
// and Go's would refuse or rewrite: a header block written by hand.
func rawTar(members [][3]string) []byte {
	var out bytes.Buffer
	for _, m := range members {
		kind, name, link := m[0], m[1], m[2]
		// A name or a link over the 100 bytes a header has for it goes
		// in a pax record before the member, whole: a temporary
		// directory's path alone is that long on macOS, and a name cut
		// short would be another name.
		if records := paxRecord("path", name) + paxRecord("linkpath", link); records != "" {
			block := make([]byte, 512)
			copy(block, "PaxHeaders/member")
			copy(block[100:], "0000644\x00")
			copy(block[108:], "0000000\x00")
			copy(block[116:], "0000000\x00")
			copy(block[124:], fmt.Sprintf("%011o\x00", len(records)))
			copy(block[136:], "00000000000\x00")
			copy(block[148:], "        ")
			block[156] = 'x'
			copy(block[257:], "ustar\x0000")
			sum := 0
			for _, b := range block {
				sum += int(b)
			}
			copy(block[148:], fmt.Sprintf("%06o\x00 ", sum))
			out.Write(block)
			out.WriteString(records)
			out.Write(make([]byte, (512-len(records)%512)%512))
		}
		if len(name) > 100 {
			name = name[:100]
		}
		if len(link) > 100 {
			link = link[:100]
		}
		body := ""
		block := make([]byte, 512)
		copy(block, name)
		copy(block[100:], "0000644\x00")
		copy(block[108:], "0000000\x00")
		copy(block[116:], "0000000\x00")
		flag := byte('0')
		switch kind {
		case "file":
			body = "gotcha\n"
		case "dir":
			flag = '5'
			copy(block[100:], "0000755\x00")
		case "link":
			flag = '2'
		case "hard":
			flag = '1'
		}
		copy(block[124:], fmt.Sprintf("%011o\x00", len(body)))
		copy(block[136:], "00000000000\x00")
		copy(block[148:], "        ")
		block[156] = flag
		copy(block[157:], link)
		copy(block[257:], "ustar\x0000")
		sum := 0
		for _, b := range block {
			sum += int(b)
		}
		copy(block[148:], fmt.Sprintf("%06o\x00 ", sum))
		out.Write(block)
		out.WriteString(body)
		out.Write(make([]byte, (512-len(body)%512)%512))
	}
	out.Write(make([]byte, 1024))
	return out.Bytes()
}

// paxRecord is the pax extended header record that gives a member its
// path or its link's, "" for a value the header itself has room for.
// A record is its own length in decimal, a space, key=value and a
// newline.
func paxRecord(key, value string) string {
	if len(value) <= 100 {
		return ""
	}
	rest := " " + key + "=" + value + "\n"
	n := len(rest) + 1
	for len(strconv.Itoa(n))+len(rest) != n {
		n = len(strconv.Itoa(n)) + len(rest)
	}
	return strconv.Itoa(n) + rest
}

// TestArchiveTraversal extracts archives built to write outside the
// directory they are extracted into, as tar and as zip: names with `..`,
// absolute names, Windows spellings, a NUL byte, a symbolic link and
// then a member through it, a hard link to a file outside, a directory
// over a link; and the ordinary oddities: a member twice, a directory
// after its children, a file where a directory is. Each hostile member
// must be reported, the others extracted, and nothing may exist
// afterwards beside the destination but what was there before.
func TestArchiveTraversal(t *testing.T) {
	slow(t, "unpacks hostile archives with the system's tools beside")
	t.Parallel()
	bin := archiveTool(t)
	type member = [3]string
	cases := []struct {
		name    string
		members []member
		written int
		refused []string
		zipOnly bool
		tarOnly bool
	}{
		{"dot-dot", []member{{"file", "../escaped", ""}, {"file", "ok", ""}}, 1, []string{"../escaped: a .. element in the name"}, false, false},
		{"dot-dot inside", []member{{"file", "ok/../../escaped", ""}, {"file", "a/b/../c", ""}}, 0, []string{"ok/../../escaped: a .. element in the name", "a/b/../c: a .. element in the name"}, false, false},
		{"absolute", []member{{"file", "ABS/escaped", ""}}, 0, []string{"/escaped: an absolute name"}, false, false},
		{"windows", []member{{"file", "..\\escaped", ""}, {"file", "C:\\escaped", ""}, {"file", "c:escaped", ""}, {"file", "\\\\host\\share", ""}}, 0, []string{"..\\escaped: a backslash in the name", "C:\\escaped: a name with a drive letter", "c:escaped: a name with a drive letter", "\\\\host\\share: a backslash in the name"}, false, false},
		{"NUL", []member{{"file", "nul\x00name", ""}}, 0, []string{"a NUL byte in the name"}, true, false},
		{"through a link", []member{{"link", "door", "../outside"}, {"file", "door/through", ""}}, 1, []string{"door/through: the path leads through the symbolic link door"}, false, false},
		{"through an absolute link", []member{{"link", "door", "ABS/outside"}, {"file", "door/through", ""}}, 1, []string{"door/through: the path leads through the symbolic link door"}, false, false},
		{"through a link below", []member{{"dir", "ok/", ""}, {"link", "ok/door", "../../outside"}, {"file", "ok/door/sub/through", ""}}, 2, []string{"ok/door/sub/through: the path leads through the symbolic link ok/door"}, false, false},
		{"a directory over a link", []member{{"link", "door", "../outside"}, {"dir", "door/", ""}}, 1, []string{"door/: a symbolic link is in the place of the directory"}, false, false},
		{"a file over a link", []member{{"link", "door", "../outside/victim"}, {"file", "door", ""}}, 2, nil, false, false},
		{"hard links", []member{{"hard", "h1", "../outside/victim"}, {"hard", "h2", "ABS/outside/victim"}, {"link", "door", "../outside"}, {"hard", "h3", "door/victim"}, {"file", "real", ""}, {"hard", "h4", "real"}}, 3, []string{"h1: the link target has a .. element in the name", "h2: the link target has an absolute name", "h3: the link target: the path leads through the symbolic link door"}, false, true},
		{"twice", []member{{"file", "twice", ""}, {"file", "twice", ""}}, 2, nil, false, false},
		{"a directory after its children", []member{{"file", "d/child", ""}, {"dir", "d/", ""}}, 2, nil, false, false},
		{"a file where a directory is", []member{{"file", "d/child", ""}, {"file", "d", ""}, {"dir", "f/", ""}, {"file", "f", ""}}, 2, []string{"d: a directory is in its place", "f: a directory is in its place"}, false, false},
	}
	for _, format := range []string{"tar", "zip"} {
		for _, c := range cases {
			if (format == "tar" && c.zipOnly) || (format == "zip" && c.tarOnly) {
				continue
			}
			t.Run(format+"/"+c.name, func(t *testing.T) {
				parent := t.TempDir()
				outside := filepath.Join(parent, "outside")
				if err := os.Mkdir(outside, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(outside, "victim"), []byte("intact\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				// ABS stands for the parent directory, as an absolute
				// path an archive would name.
				members := make([]member, len(c.members))
				for i, m := range c.members {
					members[i] = member{m[0], strings.ReplaceAll(m[1], "ABS", parent), strings.ReplaceAll(m[2], "ABS", parent)}
				}
				path := filepath.Join(parent, "evil."+format)
				if format == "tar" {
					if err := os.WriteFile(path, rawTar(members), 0o644); err != nil {
						t.Fatal(err)
					}
				} else {
					f, err := os.Create(path)
					if err != nil {
						t.Fatal(err)
					}
					w := zip.NewWriter(f)
					for _, m := range members {
						h := &zip.FileHeader{Name: m[1], Method: zip.Deflate}
						body := "gotcha\n"
						switch m[0] {
						case "dir":
							h.SetMode(os.ModeDir | 0o755)
							body = ""
						case "link":
							h.SetMode(os.ModeSymlink | 0o777)
							body = m[2]
						default:
							h.SetMode(0o644)
						}
						// CreateRaw would be needed to keep Go from
						// refusing nothing: CreateHeader takes any name.
						mw, err := w.CreateHeader(h)
						if err != nil {
							t.Fatal(err)
						}
						if _, err := io.WriteString(mw, body); err != nil {
							t.Fatal(err)
						}
					}
					if err := w.Close(); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
				dest := filepath.Join(parent, "dest")
				report, err := output(bin, format+"-extract", path, dest)
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(strings.TrimSuffix(string(report), "\n"), "\n")
				if !strings.HasPrefix(lines[0], fmt.Sprintf("%d written, ", c.written)) {
					t.Errorf("want %d members written, got: %s", c.written, lines[0])
				}
				if len(lines)-1 != len(c.refused) {
					t.Errorf("want %d members refused, got:\n%s", len(c.refused), report)
				}
				for _, want := range c.refused {
					want = strings.ReplaceAll(want, "/escaped: an absolute", parent+"/escaped: an absolute")
					if !strings.Contains(string(report), want) {
						t.Errorf("the report does not say %q:\n%s", want, report)
					}
				}
				// Nothing beside the destination but what was there.
				entries, err := os.ReadDir(parent)
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, e := range entries {
					names = append(names, e.Name())
				}
				if got := strings.Join(names, " "); got != "dest evil."+format+" outside" {
					t.Errorf("beside the destination there is now: %s", got)
				}
				inside, _ := os.ReadDir(outside)
				if victim := mustRead(t, filepath.Join(outside, "victim")); len(inside) != 1 || string(victim) != "intact\n" {
					t.Errorf("the directory outside holds %d entries and its file reads %q", len(inside), victim)
				}
				if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o755 {
					t.Errorf("the directory outside changed mode: %v %v", info, err)
				}
			})
		}
	}
}
