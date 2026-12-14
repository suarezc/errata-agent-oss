// Package inbound reads Linq's iMessage webhooks into Core: it checks each
// one's signature, takes each event once, records receipts, edits and
// tapbacks, and hands the owner's messages to Core's conversation. The owner's
// server serves it.
package inbound

import (
	"context"
	"io"
	"net/http"
	"strings"

	"errata-agent/internal/channel/imessage"
	"errata-agent/internal/core"
	"errata-agent/internal/files"
)

// BodyLimit is the largest webhook body read.
const BodyLimit = 8 << 20

// Handler serves imessage.Path. A Channel that is off answers 404.
type Handler struct {
	Channel *imessage.Channel
	Core    *core.Core
	// Most is the most one attached file may weigh. Zero takes files.PictureBytes.
	Most int64
}

func (h Handler) most() int64 {
	if h.Most > 0 {
		return h.Most
	}
	return files.PictureBytes
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	channel := h.Channel
	if !channel.On() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, BodyLimit))
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the request body could not be read",
			"error": err.Error()})
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if err := channel.Verify(raw, r.Header); err != nil {
		channel.Refuse(map[string]any{"reason": "the signature is missing or does not match",
			"error": err.Error()})
		w.WriteHeader(http.StatusForbidden)
		return
	}
	event, err := imessage.Parse(raw)
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the body is not a webhook this build reads",
			"error": err.Error()})
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !channel.Takes(event.ID) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch event.Type {
	case imessage.MessageReceived:
		h.arrived(channel, event)
	case imessage.MessageEdited:
		h.edited(channel, event)
	case imessage.MessageDelivered, imessage.MessageRead, imessage.MessageFailed:
		h.receipt(channel, event)
	case imessage.ReactionAdded, imessage.ReactionRemoved:
		h.tapback(channel, event)
	default:
		if channel.Seen(event.ID) {
			break
		}
		channel.Record(imessage.EventSkipped, "",
			map[string]any{"eventId": event.ID, "type": event.Type})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h Handler) arrived(channel *imessage.Channel, event imessage.Event) {
	arrived, err := event.Message()
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the message could not be read",
			"eventId": event.ID, "error": err.Error()})
		return
	}
	if arrived.FromMe {
		if channel.Seen(event.ID) {
			return
		}
		channel.Record(imessage.EventSkipped, "", map[string]any{
			"eventId": event.ID, "type": event.Type, "reason": "this line sent it",
			"messageId": arrived.MessageID,
		})
		return
	}
	if !channel.FromOwner(arrived.From) {
		channel.Refuse(map[string]any{"reason": "not the owner's handle",
			"eventId": event.ID, "from": imessage.Masked(arrived.From)})
		return
	}
	if channel.SeenMessage(arrived.MessageID) {
		return
	}
	body := strings.TrimSpace(arrived.Text)
	if body == "" && len(arrived.Media) == 0 {
		body = core.NothingReadable
	}
	reached := imessage.Reached{EventID: event.ID, MessageID: arrived.MessageID,
		ChatID: arrived.ChatID, Service: arrived.Service, Group: arrived.Group}
	h.Core.Reads(func(ctx context.Context) {
		channel.Reading(ctx, reached)
		_, _ = h.Core.InboundFrom(ctx, imessage.Name, body, core.Under{
			SID: arrived.MessageID, Arrived: h.media(ctx, channel, arrived.Media),
		})
	})
}

func (h Handler) edited(channel *imessage.Channel, event imessage.Event) {
	edit, err := event.Edit()
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the edit could not be read",
			"eventId": event.ID, "error": err.Error()})
		return
	}
	if edit.FromMe {
		if channel.Seen(event.ID) {
			return
		}
		channel.Record(imessage.EventSkipped, "", map[string]any{
			"eventId": event.ID, "type": event.Type, "reason": "this line edited it",
			"messageId": edit.MessageID,
		})
		return
	}
	if !channel.FromOwner(edit.From) {
		channel.Refuse(map[string]any{"reason": "not the owner's handle",
			"eventId": event.ID, "from": imessage.Masked(edit.From)})
		return
	}
	if channel.Seen(event.ID) {
		return
	}
	was := channel.Told(edit.MessageID)
	channel.Record(imessage.EventEdited, "", map[string]any{
		"eventId": event.ID, "messageId": edit.MessageID, "chatId": edit.ChatID,
		"partIndex": edit.PartIndex, "service": edit.Service, "group": edit.Group,
		"at": edit.At, "text": edit.Text, "was": was, "by": imessage.ByOwner,
	})
	line := imessage.EditLine(edit, was)
	h.Core.Reads(func(ctx context.Context) {
		_, _ = h.Core.InboundFrom(ctx, imessage.Name, line, core.Under{})
	})
}

func (h Handler) receipt(channel *imessage.Channel, event imessage.Event) {
	arrived, err := event.Message()
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the receipt could not be read",
			"eventId": event.ID, "error": err.Error()})
		return
	}
	if channel.Seen(event.ID) {
		return
	}
	payload := map[string]any{
		"eventId": event.ID, "messageId": arrived.MessageID, "chatId": arrived.ChatID,
		"service": arrived.Service,
	}
	if text := channel.Told(arrived.MessageID); text != "" {
		payload["text"] = text
	}
	switch event.Type {
	case imessage.MessageDelivered:
		payload["at"] = arrived.DeliveredAt
		channel.Record(imessage.EventDelivered, "", payload)
	case imessage.MessageRead:
		payload["by"], payload["at"] = imessage.ByOwner, arrived.ReadAt
		channel.Record(imessage.EventRead, "", payload)
	case imessage.MessageFailed:
		payload["at"], payload["reason"] = arrived.FailedAt, arrived.Reason
		payload["code"], payload["detailCode"] = arrived.Code, arrived.DetailCode
		channel.Record(imessage.EventFailed, "", payload)
	}
}

func (h Handler) tapback(channel *imessage.Channel, event imessage.Event) {
	back, err := event.Tapback()
	if err != nil {
		channel.Refuse(map[string]any{"reason": "the tapback could not be read",
			"eventId": event.ID, "error": err.Error()})
		return
	}
	if channel.Seen(event.ID) {
		return
	}
	added := event.Type == imessage.ReactionAdded
	operation := imessage.OperationRemove
	if added {
		operation = imessage.OperationAdd
	}
	on := channel.Told(back.MessageID)
	payload := map[string]any{
		"eventId": event.ID, "messageId": back.MessageID, "partIndex": back.PartIndex,
		"tapback": back.Kind, "operation": operation, "chatId": back.ChatID,
		"service": back.Service, "at": back.At,
	}
	if back.FromMe {
		payload["by"] = imessage.ByAgent
	} else {
		payload["by"] = imessage.ByOwner
	}
	if strings.TrimSpace(back.Emoji) != "" {
		payload["emoji"] = back.Emoji
	}
	if on != "" {
		payload["text"] = on
	}
	channel.Record(imessage.EventReaction, "", payload)
	if back.FromMe {
		return
	}
	if !channel.FromOwner(back.From) {
		channel.Refuse(map[string]any{"reason": "not the owner's handle",
			"eventId": event.ID, "from": back.From})
		return
	}
	line := imessage.TapbackLine(back, added, on)
	reached := imessage.Reached{EventID: event.ID, MessageID: back.MessageID,
		ChatID: back.ChatID, Service: back.Service,
		Group: channel.GroupChat(back.ChatID)}
	h.Core.Reads(func(ctx context.Context) {
		channel.Reading(ctx, reached)
		_, _ = h.Core.InboundFrom(ctx, imessage.Name, line, core.Under{})
	})
}

func (h Handler) media(ctx context.Context, channel *imessage.Channel,
	sent []imessage.Media) []core.Arrival {

	out := make([]core.Arrival, 0, len(sent))
	for index, one := range sent {
		if index >= core.MaxMedia {
			break
		}
		body, kind, err := channel.Fetch(ctx, one.URL, h.most())
		if strings.TrimSpace(kind) == "" {
			kind = one.MIME
		}
		if err != nil {
			channel.Refuse(map[string]any{
				"reason": "what arrived on the message could not be fetched",
				"type":   one.MIME, "error": err.Error(),
			})
			out = append(out, core.Arrival{MIME: one.MIME, Wound: err.Error()})
			continue
		}
		out = append(out, core.Arrival{Bytes: body, MIME: kind})
	}
	return out
}
