package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"errata-agent/internal/files"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const BoxPrefix = "/box/"

type boxCallKey struct{}

// fromBox answers a request whose bearer token belongs to a bash command running on
// the conversation's leased box. A /box/ route answers nothing else.
func (s *Server) fromBox(w http.ResponseWriter, r *http.Request) bool {
	boxRoute := strings.HasPrefix(r.URL.Path, BoxPrefix)
	token := bearer(r)
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.ctx.Config.Token)) == 1 || s.ctx.Core == nil || s.ctx.Core.Runner == nil {
		if boxRoute {
			writeError(w, http.StatusUnauthorized, runner.ErrNoBoxCall.Error())
		}
		return boxRoute
	}
	call, err := s.ctx.Core.Runner.BoxCallFor(token, r.RemoteAddr)
	switch {
	case errors.Is(err, runner.ErrNotTheBox):
		writeError(w, http.StatusUnauthorized, err.Error())
		return true
	case err != nil:
		if boxRoute {
			writeError(w, http.StatusUnauthorized, err.Error())
		}
		return boxRoute
	}
	if !boxMay(r) {
		writeError(w, http.StatusForbidden, "a command on the box reaches "+BoxPrefix+
			", GET /status and GET /steps/{id}/turns and /tasks/{id}/turns, and nothing else")
		return true
	}
	s.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), boxCallKey{}, call)))
	return true
}

func bearer(r *http.Request) string {
	given, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found {
		return ""
	}
	return strings.TrimSpace(given)
}

func boxMay(r *http.Request) bool {
	path := r.URL.Path
	if strings.HasPrefix(path, BoxPrefix) {
		return true
	}
	if r.Method != http.MethodGet {
		return false
	}
	if path == "/status" {
		return true
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	return len(parts) == 3 && (parts[0] == "steps" || parts[0] == "tasks") && parts[2] == "turns"
}

func boxCallOf(r *http.Request) (*runner.BoxCall, error) {
	call, _ := r.Context().Value(boxCallKey{}).(*runner.BoxCall)
	if call == nil {
		return nil, runner.ErrNoBoxCall
	}
	return call, nil
}

func (s *Server) boxRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /box/files", s.json(s.boxFind))
	mux.HandleFunc("POST /box/files", s.json(s.boxPut))
	mux.HandleFunc("GET /box/files/{id}", s.boxGet)
	mux.HandleFunc("POST /box/files/{id}/send", s.json(s.boxSend))
	mux.HandleFunc("POST /box/pictures", s.json(s.boxShow))
}

type boxFileRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Bytes       int    `json:"bytes,omitempty"`
	Pages       int    `json:"pages,omitempty"`
	Description string `json:"description,omitempty"`
	Title       string `json:"title,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`
}

func fileRow(f runner.BoxFile) boxFileRow {
	a := f.Artifact
	row := boxFileRow{ID: a.ID, Name: f.Name, Type: f.Type, CreatedAt: a.CreatedAt,
		Bytes: metaInt(a.Meta, "bytes"), Pages: metaInt(a.Meta, "pages")}
	row.Description, _ = a.Meta[runner.MetaFileDescription].(string)
	if row.Description == "" && a.Kind != store.KindFile && a.Kind != store.KindPDF {
		row.Description = oneLineOf(a.Body, 200)
	}
	if a.Title != f.Name {
		row.Title = a.Title
	}
	return row
}

func metaInt(meta map[string]any, key string) int {
	switch n := meta[key].(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func oneLineOf(text string, most int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most]) + "…"
	}
	return text
}

func (s *Server) boxFind(r *http.Request) (any, error) {
	call, err := boxCallOf(r)
	if err != nil {
		return nil, err
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	found, err := call.Find(strings.Fields(r.URL.Query().Get("q")), limit)
	if err != nil {
		return nil, err
	}
	rows := make([]boxFileRow, 0, len(found))
	for _, one := range found {
		rows = append(rows, fileRow(one))
	}
	return map[string]any{"files": rows}, nil
}

func (s *Server) boxGet(w http.ResponseWriter, r *http.Request) {
	call, err := boxCallOf(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	file, err := call.Get(r.PathValue("id"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no artifact has the id "+r.PathValue("id"))
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", file.Type)
	w.Header().Set("Content-Disposition",
		mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	w.Header().Set("X-Errata-Id", file.Artifact.ID)
	w.Header().Set("Content-Length", strconv.Itoa(len(file.Data)))
	_, _ = w.Write(file.Data)
}

func (s *Server) boxPut(r *http.Request) (any, error) {
	call, err := boxCallOf(r)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, runner.FileLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > runner.FileLimit {
		return nil, fmt.Errorf("%w: the file is past the %d bytes the record takes",
			errBadRequest, runner.FileLimit)
	}
	query := r.URL.Query()
	var printed *runner.Printed
	if query.Get("print") != "" {
		printed = &runner.Printed{From: query.Get("from")}
		printed.Images, _ = strconv.Atoi(query.Get("images"))
		printed.Loaded, _ = strconv.Atoi(query.Get("loaded"))
	}
	artifact, err := call.Put(query.Get("name"), query.Get("description"), data, printed)
	if err != nil {
		return nil, err
	}
	contentType, _ := artifact.Meta["contentType"].(string)
	return fileRow(runner.BoxFile{Artifact: artifact, Type: contentType,
		Name: runner.FileName(artifact, contentType)}), nil
}

func (s *Server) boxSend(r *http.Request) (any, error) {
	call, err := boxCallOf(r)
	if err != nil {
		return nil, err
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := readJSONAllowingEmpty(r, &body); err != nil {
		return nil, err
	}
	return call.Send(r.Context(), r.PathValue("id"), body.Text)
}

func (s *Server) boxShow(r *http.Request) (any, error) {
	call, err := boxCallOf(r)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, files.PictureBytes*2+1))
	if err != nil {
		return nil, err
	}
	if len(data) > files.PictureBytes*2 {
		return nil, fmt.Errorf("%w: a picture past %d bytes is not shown",
			errBadRequest, files.PictureBytes*2)
	}
	query := r.URL.Query()
	shown, err := call.Show(query.Get("id"), query.Get("sha256"), query.Get("note"), data)
	if err != nil {
		return nil, err
	}
	return map[string]any{"shown": shown, "most": runner.ShownMost}, nil
}
