package trial

import "testing"

func TestAPriceInAGoalReachesTheAgentAsWritten(t *testing.T) {
	t.Setenv("ERRATA_TRIAL_HOST", "https://site.example")
	for said, want := range map[string]string{
		"It is $18.16 with a $1.82 deposit.":    "It is $18.16 with a $1.82 deposit.",
		"Book it at ${ERRATA_TRIAL_HOST}/room":  "Book it at https://site.example/room",
		"Book it at ${ERRATA_TRIAL_UNSET}/room": "Book it at ${ERRATA_TRIAL_UNSET}/room",
	} {
		if got := expand(said); got != want {
			t.Errorf("expand(%q) = %q, want %q", said, got, want)
		}
	}
}
