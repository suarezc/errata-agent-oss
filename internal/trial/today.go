package trial

import (
	"fmt"
	"strings"
	"time"
)

// Today moves every instant a condition names by the whole days, counted in
// zone, that put its `now` on today's date at the same wall-clock time. The
// model may know the real date, and a condition dated weeks back then reads
// its own asks as stale. A keepDate condition stays as
// written because its checks depend on the calendar.
func Today(trials []Trial, today time.Time, zone *time.Location) ([]Trial, error) {
	out := make([]Trial, len(trials))
	for i, t := range trials {
		out[i] = t
		now := strings.TrimSpace(t.Now)
		if now == "" || t.KeepDate {
			continue
		}
		at, err := time.Parse(time.RFC3339, now)
		if err != nil {
			return nil, fmt.Errorf("%s: `now` is not an instant: %w", t.Name, err)
		}
		days := daysBetween(at.In(zone), today.In(zone))
		if days == 0 {
			continue
		}
		move := func(said string) string {
			when, err := time.Parse(time.RFC3339, strings.TrimSpace(said))
			if err != nil {
				return said
			}
			shifted := when.In(zone).AddDate(0, 0, days)
			if strings.HasSuffix(said, "Z") {
				return shifted.UTC().Format(time.RFC3339)
			}
			return shifted.Format(time.RFC3339)
		}
		out[i].Now = move(t.Now)
		if t.Record != nil {
			record := *t.Record
			record.Checks = append([]RoadCheck(nil), t.Record.Checks...)
			for c := range record.Checks {
				if record.Checks[c].Moments.Sets == nil {
					continue
				}
				sets := make([][]string, len(record.Checks[c].Moments.Sets))
				for s, set := range record.Checks[c].Moments.Sets {
					sets[s] = make([]string, len(set))
					for m, said := range set {
						sets[s][m] = move(said)
					}
				}
				record.Checks[c].Moments.Sets = sets
			}
			out[i].Record = &record
		}
	}
	return out, nil
}

func daysBetween(from, to time.Time) int {
	a := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a).Hours() / 24)
}
