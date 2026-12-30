//go:build deox_unsplit

package framesplit

// testUnsplit is true only in a deox built with the deox_unsplit tag,
// which only the tests build (cmd/deox's TestStackUse): Measure then
// measures and splits nothing, so that a program's stack use can be
// compared with what the same compiler makes of it unsplit. No shipped
// build has the tag, and nothing at run time can set it: it is not a
// way to turn the split off.
const testUnsplit = true
