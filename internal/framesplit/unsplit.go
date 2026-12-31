//go:build !deox_unsplit

package framesplit

// testUnsplit is false in every deox but the one TestStackUse builds
// with the deox_unsplit tag (unsplit_tag.go).
const testUnsplit = false
