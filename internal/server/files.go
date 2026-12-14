package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"errata-agent/internal/turnlog"
)

func (s *Server) artifactFile(w http.ResponseWriter, r *http.Request) {
	artifact, err := s.ctx.Store.GetArtifact(r.PathValue("id"))
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	rel, _ := artifact.Meta["path"].(string)
	if strings.TrimSpace(rel) == "" {
		writeError(w, http.StatusNotFound, "artifact "+artifact.ID+" has no file")
		return
	}
	contentType, _ := artifact.Meta["contentType"].(string)
	s.serveDataFile(w, rel, contentType)
}

func (s *Server) latestShot(w http.ResponseWriter, r *http.Request) {
	step, err := s.ctx.Store.GetStep(r.PathValue("id"))
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	rel, n := turnlog.LastShot(s.ctx.Store.DataDir(), step.TaskID, step.ID)
	if n == 0 {
		writeError(w, http.StatusNotFound, "step "+step.ID+" has taken no screenshots")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	s.serveDataFile(w, rel, "image/png")
}

func (s *Server) serveDataFile(w http.ResponseWriter, rel, contentType string) {
	root := s.ctx.Store.DataDir()
	path := filepath.Join(root, filepath.Clean("/"+rel))
	if !strings.HasPrefix(path, root+string(filepath.Separator)) {
		writeError(w, http.StatusBadRequest, "that file is not in this server's data")
		return
	}
	file, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "that file is not on disk any more")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "that file is not on disk any more")
		return
	}
	if contentType == "" {
		contentType = "application/octet-stream"
		if strings.HasSuffix(strings.ToLower(path), ".png") {
			contentType = "image/png"
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// The browser opens a stored file in an opaque origin, so a saved page's script
	// cannot use the owner's session. Chrome's PDF viewer refuses a sandbox.
	if !strings.HasPrefix(strings.ToLower(contentType), "application/pdf") {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	http.ServeContent(w, &http.Request{Method: http.MethodGet}, info.Name(), info.ModTime(), file)
}
