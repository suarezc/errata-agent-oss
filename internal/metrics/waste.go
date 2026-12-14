package metrics

import (
	"encoding/json"
	"strings"

	"errata-agent/internal/runner"
)

type Waste struct {
	RefusedHands int `json:"refusedHands"`

	RepeatedHands int `json:"repeatedHands"`

	ParseRetries int `json:"parseRetries"`

	RequestFailed int `json:"requestFailed"`

	GuardMismatches int `json:"guardMismatches"`

	FirstTryRate float64 `json:"firstTryRate"`

	WasteCalls int `json:"wasteCalls"`

	WasteCallShare float64 `json:"wasteCallShare"`
}

func (w Waste) Clean() bool {
	return w.RefusedHands == 0 && w.RepeatedHands == 0 && w.ParseRetries == 0 &&
		w.RequestFailed == 0 && w.GuardMismatches == 0
}

type waster struct {
	out Waste

	hands map[string]map[string]bool

	repeating map[string]bool

	wasted int
}

func newWaster() *waster {
	return &waster{hands: map[string]map[string]bool{}, repeating: map[string]bool{}}
}

func (w *waster) hand(step, tool, detail string) {
	key := handKey(tool, detail)
	if key == "" {
		return
	}
	made := w.hands[step]
	if made == nil {
		made = map[string]bool{}
		w.hands[step] = made
	}
	if made[key] {
		w.out.RepeatedHands++
		w.repeating[step] = true
		return
	}
	made[key] = true

	delete(w.repeating, step)
}

func (w *waster) result(step, outcome, mismatch string) {
	repeated := w.repeating[step]
	delete(w.repeating, step)
	refusal := Refused(outcome)
	if refusal {
		w.out.RefusedHands++
	}
	if refusal || repeated {
		w.wasted++
	}
	if strings.TrimSpace(mismatch) != "" {
		w.out.GuardMismatches++
	}
}

func (w *waster) failed(reason, class string) {
	if class == runner.ClassCancelled {
		return
	}
	if reason == runner.RuleCallFailed {
		w.out.RequestFailed++
		return
	}
	w.out.ParseRetries++
}

func (w *waster) finish(task *Task) Waste {
	out := w.out
	out.WasteCalls = w.wasted + out.ParseRetries + out.RequestFailed
	if task.Actions > 0 {
		acted := task.Actions - w.wasted
		if acted < 0 {
			acted = 0
		}
		out.FirstTryRate = float64(acted) / float64(task.Actions)
	}
	if turns := task.Calls + out.ParseRetries + out.RequestFailed; turns > 0 {
		out.WasteCallShare = float64(out.WasteCalls) / float64(turns)
	}
	return out
}

func Refused(outcome string) bool {
	outcome = strings.ToLower(strings.TrimSpace(outcome))
	if outcome == "" {
		return false
	}
	for _, mark := range runner.RefusalMarks {
		if strings.Contains(outcome, strings.ToLower(mark)) {
			return true
		}
	}
	return false
}

func handKey(tool, detail string) string {
	tool = strings.TrimSpace(tool)
	detail = strings.TrimSpace(detail)
	if tool == "" && detail == "" {
		return ""
	}
	_, arguments, found := strings.Cut(detail, " ")
	if !found {
		return tool + " " + detail
	}
	var args map[string]any
	if json.Unmarshal([]byte(arguments), &args) != nil {
		return tool + " " + arguments
	}
	for name, value := range args {
		if value == nil {
			delete(args, name)
		}
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return tool + " " + arguments
	}
	return tool + " " + string(encoded)
}
