package approvepage

import _ "embed"

//go:embed index.html
var HTML string

//go:embed graph.html
var GraphHTML string

//go:embed metrics.html
var MetricsHTML string

//go:embed vault.html
var VaultHTML string

//go:embed gate.html
var GateHTML string
