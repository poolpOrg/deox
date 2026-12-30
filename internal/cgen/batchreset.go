package cgen

import (
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// BatchResets is the package-level let muts of the packages the tests
// of info import that a batch sets back before each test: none yet
// (#2263).
func BatchResets(info *checker.Info) []*types.Var { return nil }
