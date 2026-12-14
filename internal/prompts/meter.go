package prompts

import "time"

type Meter struct {
	Tokens int64

	Calls int

	Wall time.Duration

	CostUSD float64

	Ceiling string
}
