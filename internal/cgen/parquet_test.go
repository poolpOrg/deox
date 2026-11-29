package cgen

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pyParquet reads a Parquet file with pyarrow and prints its values as
// testdata/pqwrite.dx prints them: name, row and text, a line a value,
// floats as their bits, instants as nanoseconds.
const pyParquet = `import struct, sys
import pyarrow as pa, pyarrow.parquet as pq
t = pq.read_table(sys.argv[1])
out = []
for name in t.column_names:
    col = t.column(name)
    typ = col.type
    if pa.types.is_timestamp(typ):
        col = col.cast(pa.int64())
    for i, v in enumerate(col.to_pylist()):
        if v is None:
            s = "null"
        elif isinstance(v, bool):
            s = "true" if v else "false"
        elif isinstance(v, float):
            s = str(struct.unpack("<Q", struct.pack("<d", v))[0])
        else:
            s = str(v)
        out.append(f"{name}\t{i}\t{s}")
print("\n".join(out))
`

// TestParquetPyarrow checks that pyarrow reads what std/frame writes as
// Parquet, under each codec, value for value.
func TestParquetPyarrow(t *testing.T) {
	slow(t, "reads the Parquet that std/frame writes with pyarrow")
	t.Parallel()
	needCC(t)
	python, _ := exec.LookPath("python3")
	if python == "" || exec.Command(python, "-I", "-c", "import pyarrow").Run() != nil {
		t.Skip("python3 with the pyarrow module is not installed")
	}
	src, err := os.ReadFile("testdata/pqwrite.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "pqwrite.dx", src)
	dir := t.TempDir()
	want, err := exec.Command(bin, dir).Output()
	if err != nil {
		t.Fatalf("pqwrite: %v", err)
	}
	for _, codec := range []string{"plain", "snappy", "zstd"} {
		cmd := exec.Command(python, "-I", "-c", pyParquet, filepath.Join(dir, codec+".parquet"))
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		got, err := cmd.Output()
		if err != nil {
			t.Errorf("%s: pyarrow: %v\n%s", codec, err, stderr.String())
			continue
		}
		g := strings.Split(strings.TrimSpace(string(got)), "\n")
		w := strings.Split(strings.TrimSpace(string(want)), "\n")
		if len(g) != len(w) {
			t.Errorf("%s: pyarrow read %d values where %d were written", codec, len(g), len(w))
			continue
		}
		bad := 0
		for i := range w {
			if g[i] != w[i] {
				if bad < 5 {
					t.Errorf("%s: pyarrow read %q where %q was written", codec, g[i], w[i])
				}
				bad++
			}
		}
		if bad > 0 {
			t.Errorf("%s: %s", codec, fmt.Sprintf("%d of %d values differ", bad, len(w)))
		}
	}
}
