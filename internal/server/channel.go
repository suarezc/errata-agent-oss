package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
)

func (s *Server) twilioForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	channel := s.ctx.WhatsApp
	if !channel.On() {
		w.WriteHeader(http.StatusNotFound)
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, BodyLimit))
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the request body could not be read"})
		w.WriteHeader(http.StatusForbidden)
		return nil, false
	}
	form, err := url.ParseQuery(string(raw))
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the request body is not a form"})
		w.WriteHeader(http.StatusForbidden)
		return nil, false
	}
	signature := r.Header.Get(whatsapp.SignatureHeader)
	if !channel.Signed(signature, channel.URLFor(r), form) {
		channel.Refuse(map[string]any{"reason": "the signature is missing or does not match"})
		w.WriteHeader(http.StatusForbidden)
		return nil, false
	}
	return form, true
}

func (s *Server) twilioWhatsAppStatus(w http.ResponseWriter, r *http.Request) {
	form, ok := s.twilioForm(w, r)
	if !ok {
		return
	}
	s.ctx.WhatsApp.Reported(form)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) twilioWhatsApp(w http.ResponseWriter, r *http.Request) {
	channel := s.ctx.WhatsApp
	form, ok := s.twilioForm(w, r)
	if !ok {
		return
	}
	from := form.Get("From")
	if !channel.FromOwner(from) {
		channel.Refuse(map[string]any{"reason": "not the owner's number", "from": from})
		w.WriteHeader(http.StatusForbidden)
		return
	}

	sid := form.Get("MessageSid")
	if channel.Seen(sid) || !channel.Takes(sid) {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	body := strings.TrimSpace(form.Get("Body"))
	sent := inboundMedia(form)
	if body == "" {
		body = structured(form)
	}
	if body == "" && len(sent) == 0 {
		body = core.NothingReadable
	}

	s.ctx.Core.Reads(func(ctx context.Context) {
		_, _ = s.ctx.Core.InboundFrom(ctx, whatsapp.Name, body,
			core.Under{SID: sid, Arrived: s.fetched(ctx, channel, sent)})
	})
	w.WriteHeader(http.StatusNoContent)
}

func structured(form url.Values) string {
	lines := []string{}
	lat := strings.TrimSpace(form.Get("Latitude"))
	lon := strings.TrimSpace(form.Get("Longitude"))
	if lat != "" || lon != "" {
		place := "Location: " + lat + "," + lon
		named := []string{}
		for _, key := range []string{"Label", "Address"} {
			if value := strings.TrimSpace(form.Get(key)); value != "" {
				named = append(named, value)
			}
		}
		if len(named) > 0 {
			place += " — " + strings.Join(named, ", ")
		}
		lines = append(lines, place)
	}

	for _, key := range []string{"Vcard", "VCard", "vCard"} {
		if card := strings.TrimSpace(form.Get(key)); card != "" {
			lines = append(lines, card)
			break
		}
	}
	return strings.Join(lines, "\n")
}

type media struct {
	address string
	kind    string
}

func inboundMedia(form url.Values) []media {
	count, _ := strconv.Atoi(strings.TrimSpace(form.Get("NumMedia")))
	all := []media{}
	for index := 0; index < count && index < core.MaxMedia; index++ {
		one := media{
			address: strings.TrimSpace(form.Get(fmt.Sprintf("MediaUrl%d", index))),
			kind:    strings.TrimSpace(form.Get(fmt.Sprintf("MediaContentType%d", index))),
		}
		if one.address == "" {
			continue
		}
		all = append(all, one)
	}
	return all
}

func (s *Server) fetched(ctx context.Context, channel *whatsapp.Channel,
	sent []media) []core.Arrival {

	out := make([]core.Arrival, 0, len(sent))
	for _, one := range sent {
		body, kind, err := channel.Fetch(ctx, one.address, core.ArrivalBytes)

		if strings.TrimSpace(kind) == "" {
			kind = one.kind
		}
		if err != nil {
			channel.Record(whatsapp.EventRefused, "", map[string]any{
				"reason": "what arrived on the message could not be fetched",
				"type":   one.kind, "error": err.Error(),
			})
			out = append(out, core.Arrival{MIME: one.kind, Wound: err.Error()})
			continue
		}
		out = append(out, core.Arrival{Bytes: body, MIME: kind})
	}
	return out
}

func (s *Server) whatsAppStatus() map[string]any {
	channel := s.ctx.WhatsApp
	return map[string]any{
		"on":          channel.On(),
		"publicUrl":   channel.PublicAddress(),
		"credentials": channel.CredentialSource(),
	}
}

type whatsAppSettings struct {
	PublicURL string `json:"publicUrl"`
}

func (s *Server) setWhatsAppSettings(r *http.Request) (any, error) {
	var body whatsAppSettings
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	address, err := whatsapp.CleanPublicURL(body.PublicURL)
	if err != nil {
		return nil, err
	}
	if err := s.ctx.Store.SetSetting(whatsapp.SettingPublicURL, address); err != nil {
		return nil, err
	}
	return s.whatsAppStatus(), nil
}
