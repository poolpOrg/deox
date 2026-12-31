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
	"time"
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
	dir   string   // the cache's deps directory
	skip  string   // a directory whose files are never a dependency: the build's own
	named []string // the files the flags name, known before a compile reads them
	dirs  []string // the directories the flags search, in their order (Dirs)
	env   string   // the compiler's include variables, as set (IncludeEnv)

	mu        sync.Mutex
	hashes    map[string]string   // path to sha256, "" for a file that cannot be read
	sums      map[string]setSum   // a recorded set's files, as its manifest line holds them, to their digest this build
	manifests map[string][]depSet // a manifest's text to its sets, parsed once a build
	used      map[string]bool     // the files of every set this build took or made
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
// whose source is already in key1). named are the files the compiler's
// flags name (-include x.h, a profile), which a compile is checked
// against by their bytes before and after it (Begin).
//
// The compiler's include variables (IncludeEnv), as this process has
// them, are in every set's digest: a set recorded under other values is
// a miss, since the same files found again say nothing of a header the
// directories they add now put ahead of one.
func NewDepCache(cache, skip string, named ...string) *DepCache {
	var env strings.Builder
	for _, v := range IncludeEnv {
		if val := os.Getenv(v); val != "" {
			fmt.Fprintf(&env, "%s=%s\x00", v, val)
		}
	}
	return &DepCache{dir: filepath.Join(cache, "deps"), skip: skip, named: named, env: env.String(), hashes: map[string]string{}, sums: map[string]setSum{}, manifests: map[string][]depSet{}, used: map[string]bool{}}
}

// IncludeEnv are the variables gcc and clang read, for C, as more
// directories to search for a header: CPATH's as -I's after the flags'
// own, C_INCLUDE_PATH's as -isystem's after theirs. Either set is a
// reason to key objects by what their compiles read (#2426): their
// values are in no key of the cache's.
var IncludeEnv = []string{"CPATH", "C_INCLUDE_PATH"}

// changeSlack is how long before a compile's start a file's change
// still counts as during it: a system stamps a file's times from a
// clock that runs by ticks, a few milliseconds behind the one a build
// reads, and FAT by the two seconds, so an edit just after the start can
// bear a time just before it. A file changed that close to a compile is
// not cached from; the build after compiles it again and caches it then.
var changeSlack = 2 * time.Second

// changeTimeOf is changeTime, and a test's stand-in for a system that
// keeps none (Windows).
var changeTimeOf = changeTime

// Dirs gives d the directories the compiler's flags search for a
// header (-iquote, -I, -isystem, -idirafter), in the order the compiler
// searches them (cflagsSearchDirs). A set then also holds, for each file it read, the names
// under those directories where the same header would have been found
// first, as absent: one that comes to be there is a miss, a header put
// ahead along the chain (rename's review: a/x.h added before -I b's).
// The name a header was asked for is the path below the directory it
// was found in when that is one of these; for one found elsewhere (the
// system's directories, or beside the header that included it) each of
// its last three path names is taken for it, as <sys/types.h> is
// "types.h", "sys/types.h" or "include/sys/types.h", and those that are
// there when the set is recorded, which the compile did not take, are
// left out. And a header found along them that a header beside another
// includes by a quoted name would be found beside that one first: each
// directory a header of the set was found in holds the names of the
// others, absent.
//
// A relative directory is taken against this process's directory, where
// the files a set holds are made absolute too (depFiles, RuleFiles):
// left relative, no file would be found under it, and the names a
// header put ahead along it would have were not held (rename's review
// of #2493: a relative -I, or a $CPATH element such as "inc" or the
// empty one, "."). A compile that runs elsewhere reads such a directory
// from there, and its files are not under this one: they are held as
// found elsewhere, by their last names, as before.
func (d *DepCache) Dirs(dirs ...string) *DepCache {
	for _, dir := range dirs {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		d.dirs = append(d.dirs, filepath.Clean(dir))
	}
	return d
}

// absentPrefix marks a set's entry that must not be there.
const absentPrefix = "!"

// absent are the entries a set holds for files: each name along the
// search directories that would have come before the file found, absent
// now.
func (d *DepCache) absent(files []string) []string {
	if len(d.dirs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	note := func(p string) {
		if seen[p] {
			return
		}
		seen[p] = true
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			out = append(out, absentPrefix+p)
		}
	}
	sep := string(filepath.Separator)
	// The directories the set's headers were found in along the search
	// directories: where one of them, quoting an include, looks first.
	var includers []string
	incSeen := map[string]bool{}
	for _, f := range files {
		for _, dir := range d.dirs {
			if strings.HasPrefix(f, dir+sep) && !incSeen[filepath.Dir(f)] {
				incSeen[filepath.Dir(f)] = true
				includers = append(includers, filepath.Dir(f))
				break
			}
		}
	}
	for _, f := range files {
		// Every search directory f is under: one may be under another
		// (the directory the compiler runs in, $CPATH's empty element,
		// holds any directory below it), and which one the compiler
		// found f in, by what name, the set does not say. The names it
		// would have under each are all held, so that a header put
		// ahead of it along any is seen (the leader's review of #2493:
		// with the first alone, a header found in b of CPATH=":b" was
		// taken as b/y.h in ".", and one put in "." as y.h was not).
		inDirs := false
		for i, dir := range d.dirs {
			if !strings.HasPrefix(f, dir+sep) {
				continue
			}
			inDirs = true
			rel := strings.TrimPrefix(f, dir+sep)
			for _, before := range d.dirs[:i] {
				note(filepath.Join(before, rel))
			}
			// A quoted include looks beside its includer first: each
			// directory a header of the set was found in, along the
			// search directories, may hold the same name ahead of this
			// one (rename's review).
			for _, inc := range includers {
				if inc != filepath.Dir(f) {
					note(filepath.Join(inc, rel))
				}
			}
		}
		if inDirs {
			continue
		}
		parts := strings.Split(f, sep)
		for n := 1; n <= 3 && n < len(parts); n++ {
			rel := filepath.Join(parts[len(parts)-n:]...)
			for _, dir := range d.dirs {
				note(filepath.Join(dir, rel))
			}
		}
	}
	return out
}

// A Compile is what a compile is checked against when its object is
// placed: when it started, and the bytes of the files the flags name as
// they were then.
type Compile struct {
	start time.Time
	named map[string]string
}

// Begin is taken before a compile starts: an object Place puts in the
// cache was compiled from files that held still while it ran (#2426,
// asm's review: a header saved during the compile gave the object of
// the file as the compiler read it, keyed by the file as it was after).
func (d *DepCache) Begin() Compile {
	c := Compile{start: time.Now().Add(-changeSlack), named: map[string]string{}}
	for _, f := range d.named {
		c.named[f] = hashFile(f)
	}
	return c
}

// Object is where the object of key1, of extension ext (".o", ".bc"),
// lies in objDir when a recorded dependency set of it holds still: ""
// when none does, or no object was placed for it.
func (d *DepCache) Object(objDir, key1, ext string) string {
	for _, set := range d.sets(key1) {
		digest, ok := d.setDigest(set)
		if !ok || digest != set.digest {
			continue
		}
		obj := filepath.Join(objDir, key1+"-"+digest+ext)
		if st, err := os.Stat(obj); err == nil && st.Size() > 0 {
			d.mu.Lock()
			seen := d.sums[set.line].used
			if !seen {
				m := d.sums[set.line]
				m.used = true
				d.sums[set.line] = m
			}
			d.mu.Unlock()
			if !seen {
				// Once a build for a set's files (setDigest).
				d.use(set.files)
			}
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
//
// An object is left uncached, too, when a file it was compiled from may
// have changed while the compile ran: a file the flags name whose bytes
// differ from Begin's, or a file of the list changed (written, or its
// times set) at or after the compile's start, by its change time where
// the system keeps one and its time of last write elsewhere. The digest
// is of the files as they are read here, not as the build read them
// before.
func (d *DepCache) Place(objDir, key1, ext, tmp, depfile string, cmdDir string, c Compile) (string, error) {
	data, err := os.ReadFile(depfile)
	os.Remove(depfile)
	if err != nil {
		return tmp, nil
	}
	for f, before := range c.named {
		if hashFile(f) != before {
			return tmp, nil
		}
	}
	files := d.depFiles(data, cmdDir)
	for _, f := range files {
		// Read again, not taken from the build's earlier reads: one that
		// differs changed during the build (rename's review). The bytes
		// read first, then the times, so that the digest below is of
		// bytes the times show older than the compile.
		sum := hashFile(f)
		d.mu.Lock()
		earlier, seen := d.hashes[f]
		d.mu.Unlock()
		if seen && earlier != sum {
			return tmp, nil
		}
		st, err := os.Stat(f)
		if err != nil || !st.ModTime().Before(c.start) {
			return tmp, nil
		}
		if ct, ok := changeTimeOf(st); ok && !ct.Before(c.start) {
			return tmp, nil
		}
		d.mu.Lock()
		d.hashes[f] = sum
		d.mu.Unlock()
	}
	files = append(files, d.absent(files)...)
	sort.Strings(files)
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
	line   string // the files as the manifest's line holds them, "" for a set not read from one
}

// setSum is what digest made of a set's files.
type setSum struct {
	digest string
	ok     bool
	used   bool // its files noted as read by the build (use)
}

// setDigest is digest of a recorded set's files, made once a build for
// each list of them: a build's units mostly read one set, the same few
// hundred headers and a thousand absent names, and each unit's lookup
// digested it again (#2426, part 2's measure). The files' hashes are
// the build's (hash), so the same list has the same digest all build.
func (d *DepCache) setDigest(set depSet) (string, bool) {
	if set.line == "" {
		return d.digest(set.files)
	}
	d.mu.Lock()
	m, ok := d.sums[set.line]
	d.mu.Unlock()
	if ok {
		return m.digest, m.ok
	}
	digest, sumOK := d.digest(set.files)
	d.mu.Lock()
	d.sums[set.line] = setSum{digest: digest, ok: sumOK}
	d.mu.Unlock()
	return digest, sumOK
}

// digest is the digest of files' contents, sorted by path: false when one
// cannot be read (gone, or unreadable), which no recorded set can then
// match.
func (d *DepCache) digest(files []string) (string, bool) {
	h := sha256.New()
	if d.env != "" {
		fmt.Fprintf(h, "env %s\x00", d.env)
	}
	// The bytes "PATH\x00SUM\x00" each, into one buffer and hashed whole.
	var buf []byte
	for _, f := range files {
		sum := d.hash(f)
		if sum == "" {
			return "", false
		}
		buf = append(append(append(append(buf, f...), 0), sum...), 0)
	}
	h.Write(buf)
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
	sum = hashFile(f)
	d.mu.Lock()
	d.hashes[f] = sum
	d.mu.Unlock()
	return sum
}

// hashFile is the sha256 of f's bytes, "" when it cannot be read; for
// an entry that must be absent (absentPrefix), "absent" while nothing is
// at its path and "" once something is, which no digest takes.
func hashFile(f string) string {
	if p, ok := strings.CutPrefix(f, absentPrefix); ok {
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return "absent"
		}
		return ""
	}
	file, err := os.Open(f)
	if err != nil {
		return ""
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Uncached is where an object Place left out of the cache is linked
// from: moved into the build's own directory, which goes with the build,
// so that no stray is left in the cache's.
func (d *DepCache) Uncached(tmp string) string {
	if d.skip == "" {
		return tmp
	}
	own := filepath.Join(d.skip, filepath.Base(tmp))
	if os.Rename(tmp, own) != nil {
		return tmp
	}
	return own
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
	// Parsed once a build for each text: a build's units mostly hold the
	// same set, and parsing it for each was, after the digest, most of
	// a lookup's cost (#2426, part 2's measure).
	text := string(data)
	d.mu.Lock()
	sets, ok := d.manifests[text]
	d.mu.Unlock()
	if ok {
		return sets
	}
	sets = parseManifest(data)
	d.mu.Lock()
	d.manifests[text] = sets
	d.mu.Unlock()
	return sets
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
		sets = append(sets, depSet{digest: fields[0], files: fields[1:], line: line[len(fields[0]):]})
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

// A SetWhy is what one set a manifest records for an object's first key
// says now (DepCache.Why), for `deox cache why` (#2506).
type SetWhy struct {
	// Object is the set's object, "" when it is gone from the cache.
	Object string
	// Holds is whether the set's files read as they did, so that its
	// object is the one a build takes.
	Holds bool
	// Files is how many files the set holds, absent names included.
	Files int
	// Appeared are the names that were absent, a header a later one
	// along the search directories would be shadowed by, and are there
	// now; Gone the files that were read and are not.
	Appeared, Gone []string
	// Changed are the files whose time of last write or change time is
	// after the set's object was written: the manifest keeps one digest
	// a set, not one a file, so which file differs is told by the times
	// (an edit that keeps a file's size and time of last write still
	// sets its change time).
	Changed []string
}

// Why says what each set recorded for key1 says now, reading the set's
// files as a build's lookup does and writing nothing, not even the
// in-use marks Object sets: whether it holds, and when not, which of
// its files appeared, went, or changed after the object was written
// (#2506). None when key1 has no manifest.
func (d *DepCache) Why(objDir, key1, ext string) []SetWhy {
	data, err := os.ReadFile(filepath.Join(d.dir, key1))
	if err != nil {
		return nil
	}
	var out []SetWhy
	for _, set := range parseManifest(data) {
		w := SetWhy{Files: len(set.files)}
		var objTime time.Time
		obj := filepath.Join(objDir, key1+"-"+set.digest+ext)
		if st, err := os.Stat(obj); err == nil && st.Size() > 0 {
			w.Object, objTime = obj, st.ModTime()
		}
		if digest, ok := d.digest(set.files); ok && digest == set.digest && w.Object != "" {
			w.Holds = true
			out = append(out, w)
			continue
		}
		for _, f := range set.files {
			if p, absent := strings.CutPrefix(f, absentPrefix); absent {
				if _, err := os.Lstat(p); err == nil {
					w.Appeared = append(w.Appeared, p)
				}
				continue
			}
			st, err := os.Stat(f)
			if err != nil {
				w.Gone = append(w.Gone, f)
				continue
			}
			if objTime.IsZero() {
				continue
			}
			changed := st.ModTime().After(objTime)
			if ct, ok := changeTimeOf(st); ok && ct.After(objTime) {
				changed = true
			}
			if changed {
				w.Changed = append(w.Changed, f)
			}
		}
		out = append(out, w)
	}
	return out
}
