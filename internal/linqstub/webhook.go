package linqstub

import (
	"encoding/json"
	"time"
)

const Version = "2026-02-03"

const LegacyVersion = "2025-01-01"

func envelope(version, eventType, eventID string, data map[string]any) []byte {
	raw, _ := json.Marshal(map[string]any{
		"api_version": "v3", "webhook_version": version, "event_type": eventType,
		"event_id": eventID, "created_at": time.Now().UTC().Format(time.RFC3339),
		"trace_id": "0af7651916cd43dd8448eb211c80319c", "partner_id": "errata",
		"data": data,
	})
	return raw
}

func handle(number string, mine bool) map[string]any {
	return map[string]any{
		"handle": number, "id": "handle-" + number, "is_me": mine,
		"service": "iMessage", "status": "active", "joined_at": "2026-09-01T00:00:00Z",
		"left_at": nil,
	}
}

type Chat struct {
	Group   bool
	Service string
}

func (c Chat) service() string {
	if c.Service == "" {
		return "iMessage"
	}
	return c.Service
}

func Received(eventID, chatID, messageID, from, text string, media ...Part) []byte {
	return ReceivedOn(eventID, chatID, messageID, from, text, Chat{}, media...)
}

func ReceivedOn(eventID, chatID, messageID, from, text string, in Chat,
	media ...Part) []byte {

	parts := []map[string]any{}
	if text != "" {
		parts = append(parts, map[string]any{"type": "text", "value": text})
	}
	for _, one := range media {
		parts = append(parts, map[string]any{
			"type": "media", "url": one.URL, "mime_type": one.Value,
			"filename": "photo.png", "size_bytes": 1024,
		})
	}
	return ReceivedParts(eventID, chatID, messageID, from, parts, in)
}

func ReceivedParts(eventID, chatID, messageID, from string, parts []map[string]any,
	in Chat) []byte {

	return envelope(Version, "message.received", eventID, map[string]any{
		"chat": map[string]any{
			"id": chatID, "is_group": in.Group,
			"owner_handle": handle("+12025551234", true),
		},
		"id": messageID, "direction": "inbound", "sender_handle": handle(from, false),
		"parts": parts, "effect": nil, "reply_to": nil,
		"sent_at":      time.Now().UTC().Format(time.RFC3339),
		"delivered_at": nil, "read_at": nil, "service": in.service(),
	})
}

func AppCard(name, caption, subcaption, fallback string) map[string]any {
	return map[string]any{
		"type": "imessage_app",
		"app": map[string]any{"name": name, "team_id": "A1B2C3D4E5",
			"bundle_id": "com.example.app.MessageExtension"},
		"layout":        map[string]any{"caption": caption, "subcaption": subcaption},
		"fallback_text": fallback,
	}
}

func Edited(eventID, chatID, messageID, from, text string, index int, mine bool) []byte {
	direction := "inbound"
	if mine {
		direction = "outbound"
	}
	return envelope(Version, "message.edited", eventID, map[string]any{
		"chat": map[string]any{
			"id": chatID, "is_group": false, "owner_handle": handle("+12025551234", true),
		},
		"id": messageID, "direction": direction, "sender_handle": handle(from, mine),
		"part":      map[string]any{"index": index, "text": text},
		"edited_at": time.Now().UTC().Format(time.RFC3339),
	})
}

func ReceivedLegacy(eventID, chatID, messageID, from, text string) []byte {
	return envelope(LegacyVersion, "message.received", eventID, map[string]any{
		"chat_id": chatID, "from": from, "from_handle": handle(from, false),
		"is_from_me": false, "is_group": false,
		"message": map[string]any{
			"id": messageID, "created_at": time.Now().UTC().Format(time.RFC3339),
			"parts":        []map[string]any{{"type": "text", "value": text}},
			"delivered_at": nil, "read_at": nil,
			"sent_at": time.Now().UTC().Format(time.RFC3339),
		},
		"received_at": time.Now().UTC().Format(time.RFC3339),
		"service":     "iMessage",
	})
}

func Receipt(eventType, eventID, chatID, messageID, at string) []byte {
	data := map[string]any{
		"chat": map[string]any{
			"id": chatID, "is_group": false, "owner_handle": handle("+12025551234", true),
		},
		"id": messageID, "direction": "outbound",
		"sender_handle": handle("+12025551234", true),
		"parts":         []map[string]any{{"type": "text", "value": "what went out"}},
		"sent_at":       at, "service": "iMessage",
	}
	switch eventType {
	case "message.delivered":
		data["delivered_at"] = at
		data["read_at"] = nil
	case "message.read":
		data["delivered_at"] = at
		data["read_at"] = at
	}
	return envelope(Version, eventType, eventID, data)
}

func Failed(eventID, chatID, messageID string, code, detail int, reason string) []byte {
	return envelope(Version, "message.failed", eventID, map[string]any{
		"chat_id": chatID, "message_id": messageID, "code": code,
		"detail_code": detail, "reason": reason, "service": nil,
		"preferred_service": nil, "failed_at": time.Now().UTC().Format(time.RFC3339),
	})
}

func Reaction(eventType, eventID, chatID, messageID, from, kind, emoji string, mine bool) []byte {
	var custom any
	if emoji != "" {
		custom = emoji
	}
	return envelope(Version, eventType, eventID, map[string]any{
		"chat_id": chatID, "message_id": messageID, "part_index": 0,
		"reaction_type": kind, "custom_emoji": custom, "is_from_me": mine,
		"from": from, "from_handle": handle(from, mine), "service": "iMessage",
		"reacted_at": time.Now().UTC().Format(time.RFC3339), "sticker": nil,
	})
}
