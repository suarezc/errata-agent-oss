package core

import (
	"strings"
)

const (
	FromOwner = "owner"
	FromAgent = "agent"
)

type ChannelMessage struct {
	From string `json:"from"`

	Kind   string `json:"kind,omitempty"`
	TaskID string `json:"taskId,omitempty"`
	Text   string `json:"text"`
	At     string `json:"at"`
}

type Under struct {
	TaskID string `json:"taskId,omitempty"`

	SID string `json:"sid,omitempty"`

	Arrived []Arrival `json:"-"`
}

type Arrival struct {
	Bytes []byte
	MIME  string

	Wound string
}

func (u Under) Empty() bool {
	return strings.TrimSpace(u.TaskID) == ""
}
