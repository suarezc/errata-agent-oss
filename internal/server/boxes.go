package server

import (
	"errors"
	"net/http"
	"os"

	"errata-agent/internal/boxes"
	"errata-agent/internal/store"
)

type readyBody struct {
	Name string `json:"name"`

	Address string `json:"address"`
}

func (s *Server) boxReady(r *http.Request) (any, error) {
	var body readyBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	names := boxes.DefaultNames
	if s.ctx.Boxes != nil {
		names = s.ctx.Boxes.Names()
	}
	vmid, nonce, named := names.Split(body.Name)
	if !named {
		return nil, errBadRequest
	}
	box, announced, err := s.ctx.Store.BoxReady(body.Name, nonce, body.Address)
	if err != nil {
		return nil, err
	}
	answer := map[string]any{"ok": true}
	if !announced {
		if s.ctx.Boxes != nil {
			if token, rearmed := s.ctx.Boxes.Rearm(body.Name, nonce, r.RemoteAddr); rearmed {
				answer["exec_token"] = token
			}
		}
		return answer, nil
	}
	_ = s.ctx.Store.Append(boxes.EventBoxReady, store.EventIDs{}, map[string]any{
		"vmid": vmid, "address": box.Address,
	})

	token, err := s.ctx.Store.BoxExecToken(box.Name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if token != "" {
		answer["exec_token"] = token
	}
	return answer, nil
}

func (s *Server) boxBridge(w http.ResponseWriter, r *http.Request) {
	path := boxes.BridgeBin()
	file, err := os.Open(path)
	if err != nil {
		http.Error(w, "this server has no bridge binary to serve", http.StatusNotFound)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		http.Error(w, "this server has no bridge binary to serve", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "errata", info.ModTime(), file)
}
