package store

import "encoding/json"

type TaskStatus string

const (
	TaskOpen TaskStatus = "open"

	TaskScheduled TaskStatus = "scheduled"

	TaskClosed TaskStatus = "closed"

	TaskCancelling TaskStatus = "cancelling"

	TaskCancelled TaskStatus = "cancelled"
)

type StepKind string

const (
	KindWorker StepKind = "worker"

	KindLoop StepKind = "loop"

	KindExecutor StepKind = "executor"
)

type StepStatus string

const (
	StepPending StepStatus = "pending"
	StepClaimed StepStatus = "claimed"

	StepWaiting StepStatus = "waiting"

	StepParked StepStatus = "parked"
	StepDone   StepStatus = "done"

	StepProposal StepStatus = "proposal"
	StepFailed   StepStatus = "failed"
	StepSkipped  StepStatus = "skipped"
)

type ArtifactKind string

const (
	KindSource ArtifactKind = "source"

	KindDraft ArtifactKind = "draft"

	KindEvidence ArtifactKind = "evidence"

	KindProposal ArtifactKind = "proposal"

	KindAction ArtifactKind = "action"

	KindReport ArtifactKind = "report"

	KindAnswer ArtifactKind = "answer"

	KindQuestion ArtifactKind = "question"

	KindMessage ArtifactKind = "message"

	KindTranscript ArtifactKind = "transcript"

	KindDigest ArtifactKind = "digest"

	KindHTML ArtifactKind = "html"

	KindPDF ArtifactKind = "pdf"

	// KindFile is a file stored from a box that is not a PDF.
	KindFile ArtifactKind = "file"

	// KindReference is a page supplied as current reference text. Its
	// whole body is indexed, in sections, until a later load retires it.
	KindReference ArtifactKind = "reference"
)

type Constraints struct {
	TokenCap int64 `json:"token_cap,omitempty"`

	Deadline string `json:"deadline,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

type Task struct {
	ID string `json:"id"`

	EnvironmentID *string     `json:"environmentId"`
	Goal          string      `json:"goal"`
	Constraints   Constraints `json:"constraints"`
	Status        TaskStatus  `json:"status"`

	NotBefore *string `json:"notBefore"`

	AfterTaskID *string `json:"afterTaskId"`
	CreatedAt   string  `json:"createdAt"`

	ClosedAt *string `json:"closedAt"`
}

type Step struct {
	ID            string   `json:"id"`
	TaskID        string   `json:"taskId"`
	Kind          StepKind `json:"kind"`
	Title         string   `json:"title"`
	Brief         string   `json:"brief"`
	Inputs        []string `json:"inputs"`
	Depends       []string `json:"depends"`
	Consequential bool     `json:"consequential"`

	Moment       *string    `json:"moment"`
	Status       StepStatus `json:"status"`
	Summary      string     `json:"summary"`
	ResultDetail string     `json:"resultDetail"`

	ProposalID string `json:"proposalId,omitempty"`

	LogPath string `json:"logPath"`

	Meta map[string]any `json:"meta"`

	Usage Usage `json:"usage"`

	EntryID    string  `json:"entryId,omitempty"`
	ClaimedAt  *string `json:"claimedAt"`
	FinishedAt *string `json:"finishedAt"`
	CreatedAt  string  `json:"createdAt"`
}

type Artifact struct {
	ID     string  `json:"id"`
	TaskID *string `json:"taskId"`
	StepID *string `json:"stepId"`

	Kind  ArtifactKind   `json:"kind"`
	Title string         `json:"title"`
	Body  string         `json:"body"`
	Meta  map[string]any `json:"meta"`

	EntryID   string `json:"entryId,omitempty"`
	CreatedAt string `json:"createdAt"`
}

type Event struct {
	ID int64 `json:"id"`

	EnvironmentID *string `json:"environmentId"`

	StandingID *string         `json:"standingId"`
	TaskID     *string         `json:"taskId"`
	StepID     *string         `json:"stepId"`
	ArtifactID *string         `json:"artifactId"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
	At         string          `json:"at"`

	EntryID string `json:"entryId,omitempty"`
}

type EventIDs struct {
	EnvironmentID string
	StandingID    string
	TaskID        string
	StepID        string
	ArtifactID    string
	EntryID       string
	ObservationID int64
}
