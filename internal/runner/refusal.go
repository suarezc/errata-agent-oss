package runner

import (
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/tools"
)

const (
	refusalMissing = "nothing on this page or in any of its frames is"

	refusalAmbiguous = "matches more than one thing on the page"

	refusalFrames = "is in more than one frame of this page"

	refusalMismatch = "nothing was done:"

	refusalCovered = "is on the page but covered by"

	refusalNotVisible = "is on the page but not visible"
	refusalDisabled   = "is disabled"
	refusalUnstable   = "is moving"
)

var RefusalMarks = []string{
	refusalMissing,
	refusalAmbiguous,
	refusalFrames,
	refusalMismatch,
	refusalCovered,
	refusalNotVisible,
	refusalDisabled,
	refusalUnstable,
	staleRefLine,
	parse.NotAnAddress,
	tools.NoSuchTool,
}
