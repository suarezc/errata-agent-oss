package server

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"errata-agent/internal/trips"
)

func (s *Server) listTrips(*http.Request) (any, error) {
	return trips.List(s.ctx.Store.DataDir())
}

func (s *Server) tripFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("file"))
	if name == "" {
		name = trips.FileTrip
	}
	path, err := trips.File(s.ctx.Store.DataDir(), r.PathValue("id"), name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	file, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "that file is not in this trip")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "that file is not in this trip")
		return
	}

	contentType := "text/plain; charset=utf-8"
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		contentType = "image/png"
	case ".json":
		contentType = "application/json"
	default:
		if byExt := mime.TypeByExtension(filepath.Ext(path)); byExt != "" &&
			!strings.HasPrefix(byExt, "text/html") {
			contentType = byExt
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, &http.Request{Method: http.MethodGet}, info.Name(), info.ModTime(), file)
}
