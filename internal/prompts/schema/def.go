package schema

import (
	"encoding/json"

	"errata-agent/internal/model"
)

type Def struct {
	Name string

	Text string

	Args any

	Result any

	Raw json.RawMessage

	Tune []Tune

	Seats Seat

	Flags Flag
}

func (d Def) ToolDef() model.ToolDef {
	if d.Args == nil && len(d.Raw) > 0 {
		return model.ToolDef{Name: d.Name, Description: d.described(),
			Parameters: model.Strictify(d.Raw)}
	}
	return model.ToolDef{Name: d.Name, Description: d.described(),
		Parameters: Shape(d.Args, d.Tune...)}
}

func (d Def) described() string {
	if d.Result == nil {
		return d.Text
	}
	return d.Text + "\n\n" + OutputText(d.Result)
}

func (d Def) With(tune ...Tune) Def {
	d.Tune = append(append([]Tune{}, d.Tune...), tune...)
	return d
}

func (d Def) Has(flag Flag) bool { return d.Flags&flag != 0 }

type Seat uint8

const (
	Agent Seat = 1 << iota

	Worker

	Writer
)

type Flag uint16

const (
	Reads Flag = 1 << iota

	OwnWriting

	Trails

	Submits

	NeedsBrowser
)
