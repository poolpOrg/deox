package target

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// A DepCache keys a cached object by the contents of what its compile
// read, beside the key of its text and flags (#2426): where the
// compiler's flags name a file (-include x.h, -I dir), an edit of the
// file changes the object, and a key of the flags alone gave the object
// of the file before.
//
// An object's key is key1, the key of its text, flags and compiler as
// before, and a digest of its dependency set: each file the compile read,
// by path, and the sha256 of its bytes. The sets seen for key1 are kept
// in a manifest, the one record of the cache that is rewritten: a build
// hashes each set's files as they are now, and takes the object of the
// first set whose digest it finds again, under key1-digest. An object is
// placed as any (PlaceCached), never over another, so a set and its
// object never disagree; a set lost to a build that rewrote the manifest
// at once is a compile again, never a wrong object.
//
// Files are hashed every time they are asked of, once a build: an edit
// that keeps a file's size and time is an edit all the same.
type DepCache struct {
	dir  string // the cache's deps directory
	skip string // a directory whose files are never a dependency: the build's own

	mu     sync.Mutex
	hashes map[string]string // path to sha256, "" for a file that cannot be read
	used   map[string]bool   // the files of every set this build took or made
}

// ManifestSets is how many dependency sets a manifest keeps, the newest
// first: an older set is dropped, and a build that needs it again
// compiles again and records it anew.
const ManifestSets = 8

// manifestHead starts every manifest; one without it is no manifest, and
// a miss (a torn write, a file of another version or program).
const manifestHead = "deox deps 1"

// NewDepCache is a DepCache in cache, whose sets never hold a file under
// skip (the build's own directory, whose name is new each build and
// whose source is already in key1).
func NewDepCache(cache, skip string) *DepCache {
	return &DepCache{dir: filepath.Join(cache, "deps"), skip: skip, hashes: map[string]string{}, used: map[string]bool{}}
}

// Object is where the object of key1, of extension ext (".o", ".bc"),
// lies in objDir when a recorded dependency set of it holds still: ""
// when none does, or no object was placed for it.
func (d *DepCache) Object(objDir, key1, ext string) string {
	for _, set := range d.sets(key1) {
		digest, ok := d.digest(set.files)
		if !ok || digest != set.digest {
			continue
		}
		obj := filepath.Join(objDir, key1+"-"+digest+ext)
		if st, err := os.Stat(obj); err == nil && st.Size() > 0 {
			d.use(set.files)
			return obj
		}
	}
	return ""
}

// Place puts tmp, the object a compile of key1 wrote with its dependency
// list in depfile (-MD -MF, from that same compile), into objDir under
// key1 and the digest of that list as the files are now, records the
// set in key1's manifest, and returns the object's path. The depfile is
// removed. A list that cannot be read, or a file of it that cannot,
// leaves tmp uncached: the path returned is tmp itself.
func (d *DepCache) Place(objDir, key1, ext, tmp, depfile string, cmdDir string) (string, error) {
	data, err := os.ReadFile(depfile)
	os.Remove(depfile)
	if err != nil {
		return tmp, nil
	}
	files := d.depFiles(data, cmdDir)
	digest, ok := d.digest(files)
	if !ok {
		return tmp, nil
	}
	obj := filepath.Join(objDir, key1+"-"+digest+ext)
	if err := PlaceCached(tmp, obj); err != nil {
		os.Remove(tmp)
		return "", err
	}
	d.record(key1, depSet{digest: digest, files: files})
	d.use(files)
	return obj, nil
}

// use notes files as read by an object this build links.
func (d *DepCache) use(files []string) {
	d.mu.Lock()
	for _, f := range files {
		d.used[f] = true
	}
	d.mu.Unlock()
}

// Used is every file the objects this build took or made were compiled
// from, sorted, and the digest of their contents: what a record of the
// whole build (deox run's script cache) checks on its next hit.
func (d *DepCache) Used() (digest string, files []string) {
	d.mu.Lock()
	for f := range d.used {
		files = append(files, f)
	}
	d.mu.Unlock()
	sort.Strings(files)
	digest, _ = d.digest(files)
	return digest, files
}

// Holds says whether files, as they are now, have the digest a record
// noted of them (Used): false where one is gone or cannot be read.
func (d *DepCache) Holds(digest string, files []string) bool {
	got, ok := d.digest(files)
	return ok && got == digest
}

// DepFlags are the flags that make a compile write its dependency list
// to depfile, as gcc and clang both take them.
func DepFlags(depfile string) []string {
	return []string{"-MD", "-MF", depfile}
}

type depSet struct {
	digest string
	files  []string
}

// digest is the digest of files' contents, sorted by path: false when one
// cannot be read (gone, or unreadable), which no recorded set can then
// match.
func (d *DepCache) digest(files []string) (string, bool) {
	h := sha256.New()
	for _, f := range files {
		sum := d.hash(f)
		if sum == "" {
			return "", false
		}
		fmt.Fprintf(h, "%s\x00%s\x00", f, sum)
	}
	return hex.EncodeToString(h.Sum(nil))[:32], true
}

// hash is the sha256 of f's bytes, read once a build.
func (d *DepCache) hash(f string) string {
	d.mu.Lock()
	sum, ok := d.hashes[f]
	d.mu.Unlock()
	if ok {
		return sum
	}
	if file, err := os.Open(f); err == nil {
		h := sha256.New()
		if _, err := io.Copy(h, file); err == nil {
			sum = hex.EncodeToString(h.Sum(nil))
		}
		file.Close()
	}
	d.mu.Lock()
	d.hashes[f] = sum
	d.mu.Unlock()
	return sum
}

// depFiles are the files of a make rule as -MD writes it ("obj: a b \
// c"), absolute (relative to cmdDir, where the compile ran), sorted and
// without one twice, less those under the build's own directory.
func (d *DepCache) depFiles(rule []byte, cmdDir string) []string {
	text := strings.ReplaceAll(string(rule), "\\\r\n", " ")
	text = strings.ReplaceAll(text, "\\\n", " ")
	seen := map[string]bool{}
	var files []string
	for _, line := range strings.Split(text, "\n") {
		colon := ruleColon(line)
		if colon < 0 {
			continue
		}
		for _, f := range splitRuleWords(line[colon+1:]) {
			if !filepath.IsAbs(f) {
				base := cmdDir
				if base == "" {
					base, _ = os.Getwd()
				}
				f = filepath.Join(base, f)
			}
			f = filepath.Clean(f)
			if d.skip != "" && (f == d.skip || strings.HasPrefix(f, d.skip+string(filepath.Separator))) {
				continue
			}
			if !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
	}
	sort.Strings(files)
	return files
}

// ruleColon is the index of the colon that ends a rule's target, not one
// of a Windows drive ("C:\..."), or -1.
func ruleColon(line string) int {
	for i := 0; i < len(line); i++ {
		if line[i] != ':' {
			continue
		}
		if i+1 < len(line) && (line[i+1] == '\\' || line[i+1] == '/') && i == 1 {
			continue
		}
		return i
	}
	return -1
}

// splitRuleWords splits a rule's prerequisites at spaces that are not
// escaped ("\ "), undoing the escapes make's syntax asks of a name: "\ ",
// "\#" and "$$".
func splitRuleWords(s string) []string {
	var words []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '#'):
			b.WriteByte(s[i+1])
			i++
		case c == '$' && i+1 < len(s) && s[i+1] == '$':
			b.WriteByte('$')
			i++
		case c == ' ' || c == '\t' || c == '\r':
			flush()
		default:
			b.WriteByte(c)
		}
	}
	flush()
	return words
}

// sets are the dependency sets key1's manifest records, newest first;
// none when there is no manifest, or one that does not read whole.
func (d *DepCache) sets(key1 string) []depSet {
	data, err := os.ReadFile(filepath.Join(d.dir, key1))
	if err != nil {
		return nil
	}
	return parseManifest(data)
}

// parseManifest reads a manifest: its head line, then a set a line, a
// digest and the set's files, tab-separated, and an "end" line last. One
// that lacks either is nothing: torn, or not a manifest.
func parseManifest(data []byte) []depSet {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	if !sc.Scan() || sc.Text() != manifestHead {
		return nil
	}
	var sets []depSet
	for sc.Scan() {
		line := sc.Text()
		if line == "end" {
			return sets
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 1 || len(fields[0]) != 32 {
			return nil
		}
		sets = append(sets, depSet{digest: fields[0], files: fields[1:]})
	}
	return nil
}

// record writes key1's manifest again with set first and the sets it
// held after it, ManifestSets of them at most, whole, under a name of its
// own renamed over it: two builds that record at once each write a whole
// manifest, and the set of the one renamed first is lost, which costs a
// compile, never a wrong object.
func (d *DepCache) record(key1 string, set depSet) {
	if os.MkdirAll(d.dir, 0o755) != nil {
		return
	}
	sets := []depSet{set}
	for _, s := range d.sets(key1) {
		if s.digest == set.digest || len(sets) >= ManifestSets {
			continue
		}
		sets = append(sets, s)
	}
	var b strings.Builder
	b.WriteString(manifestHead + "\n")
	for _, s := range sets {
		b.WriteString(s.digest)
		for _, f := range s.files {
			if strings.ContainsAny(f, "\t\n") {
				return // a name the manifest cannot hold: the set is not recorded
			}
			b.WriteString("\t" + f)
		}
		b.WriteString("\n")
	}
	b.WriteString("end\n")
	name := filepath.Join(d.dir, key1)
	// A name of its own for each write, two goroutines of one build too.
	f, err := os.CreateTemp(d.dir, key1+".*.tmp")
	if err != nil {
		return
	}
	tmp := f.Name()
	_, werr := f.WriteString(b.String())
	if cerr := f.Close(); werr != nil || cerr != nil || os.Rename(tmp, name) != nil {
		os.Remove(tmp)
	}
}
