package checker

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/target"
)

// checkLink refuses a link line the driver could not follow (SPEC
// §8.6): a prefix it does not know, a prefix with no name after it, a
// framework on a system that has none, and a package pkg-config does
// not find.
func (c *Checker) checkLink(d *ast.LinkDecl) {
	prefix, name := target.SplitLink(d.Lib)
	if prefix == "" {
		return
	}
	switch prefix {
	case "pkg-config", "framework":
	default:
		c.errorf(d.At, "link %q: no prefix %s: is known; a link line names a library (link \"z\"), a package of pkg-config (link \"pkg-config:gtk4\") or a framework (link \"framework:Cocoa\")", d.Lib, prefix)
		return
	}
	if strings.TrimSpace(name) == "" {
		c.errorf(d.At, "link %q names nothing after %s:; write the name, as in link \"%s:%s\"", d.Lib, prefix, prefix, map[string]string{"pkg-config": "gtk4", "framework": "Cocoa"}[prefix])
		return
	}
	t := c.cfg.Target.Resolve()
	if t.IsFreestanding() || t.IsWasm() {
		// The driver refuses every link line there, and says why.
		return
	}
	switch prefix {
	case "framework":
		if !t.IsOS("darwin") {
			c.errorf(d.At, "link %q: frameworks are macOS's, and this build is for %s; move the line into a file of the package named with _darwin.dx (SPEC §8.5), beside what it declares of %s", d.Lib, t.OS, name)
		}
	case "pkg-config":
		if _, _, err := target.PkgConfig(name); err != nil {
			c.errorf(d.At, "link %q: %v", d.Lib, err)
		}
	}
}
