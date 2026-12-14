package promptfiles

import (
	"embed"
)

//go:embed *.md
var Files embed.FS

//go:embed writer-desk.md
var WriterDesk string

//go:embed shadow-desk.md
var ShadowDesk string

//go:embed memo.md
var Memo string

//go:embed agent.md
var Agent string

//go:embed head.md
var Head string
