package server

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	approvepage "errata-agent/approve"
	"errata-agent/internal/trial"
)

func (s *Server) gateRuns() string {
	return filepath.Join(s.ctx.Store.DataDir(), trial.RunsSubdir)
}

func (s *Server) gateJSON(r *http.Request) (any, error) {
	pin, _, err := trial.LoadGate(trial.GateFile)
	if err != nil {

		pin = trial.Gate{}
	}
	out := map[string]any{"pin": pin, "runs": []trial.GateRun{}}
	if name := strings.TrimSpace(r.URL.Query().Get("run")); name != "" {

		if condition := strings.TrimSpace(r.URL.Query().Get("condition")); condition != "" {
			records, err := trial.LoadGateRecords(s.gateRuns(), name, condition)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", errBadRequest, err)
			}
			out["records"] = records
			return out, nil
		}
		run, err := trial.LoadGateRun(s.gateRuns(), name)
		if err != nil {

			return nil, fmt.Errorf("%w: %v", errBadRequest, err)
		}
		out["run"] = run
		return out, nil
	}
	runs, err := trial.GateRuns(s.gateRuns())
	if err != nil {
		return nil, err
	}
	out["runs"] = runs
	return out, nil
}

func (s *Server) gatePage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(approvepage.GateHTML))
}
