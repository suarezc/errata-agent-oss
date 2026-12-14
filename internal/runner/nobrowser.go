package runner

import "sync/atomic"

// NoBrowserConfigured is what browser_open returns when the server was
// started with no browser setting.
const NoBrowserConfigured = "No browser is configured on this server, so nothing was opened. " +
	"ERRATA_AGENT_BROWSER is unset."

var noBrowser atomic.Bool

// ReportNoBrowser makes every browser_open call return NoBrowserConfigured.
// The server sets it when ERRATA_AGENT_BROWSER is unset, so the model is not
// shown the fake browser's canned pages as if they were real.
func ReportNoBrowser(on bool) { noBrowser.Store(on) }

func reportsNoBrowser() bool { return noBrowser.Load() }

// NoBrowser says whether the server was started with no browser configured.
func NoBrowser() bool { return noBrowser.Load() }
