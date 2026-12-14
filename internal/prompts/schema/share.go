package schema

import (
	"encoding/json"
	"strings"

	"errata-agent/internal/model"
)

const ShareArtifactTool = "share_artifact"

type ShareArgs struct {
	ArtifactID string `json:"artifactId" desc:"The artifact to share, by the id the record gave it — artifact-01M2TEZ4B82F9H5M7K3N6P0R8S."`
	Public     bool   `json:"public" desc:"True makes an address anybody can open, for 7 days. Set it only when the owner asked for a link other people can open."`
}

var ShareArtifact = Def{
	Name: ShareArtifactTool,
	Text: "Give one artifact a web address, and answer with it. Use it when the thing " +
		"you made is the answer: a map, a document, a picture. The owner gets a link " +
		"instead of a description. By default the link opens only for the owner, signed " +
		"in on the site. Set public to true only when the owner asks for a link that " +
		"other people can open. A public address needs no sign-in, anybody holding it " +
		"reads the artifact, and it expires after 7 days. The owner can revoke either " +
		"kind sooner.",
	Args:   ShareArgs{},
	Result: ShareResult{},
	Seats:  Agent | Worker,
}

func ShareArtifactDef() model.ToolDef { return ShareArtifact.ToolDef() }

func ShareCall(args json.RawMessage) ShareArgs {
	var in ShareArgs
	_ = json.Unmarshal(args, &in)
	return ShareArgs{ArtifactID: strings.TrimSpace(in.ArtifactID), Public: in.Public}
}

const (
	SharePrivate = "private"
	SharePublic  = "public"
)

type ShareResult struct {
	Status    string `json:"status" enum:"ok|refused|error" desc:"ok: the artifact has an address. refused: the call gave no artifact id. error: the tool could not share it."`
	Reason    string `json:"reason,omitempty" enum:"nothing_given|store_error" desc:"The cause of the refusal or the failure."`
	Artifact  string `json:"artifact,omitempty" desc:"The id of the shared artifact."`
	Share     string `json:"share,omitempty" desc:"The id of the share on the record."`
	Scope     string `json:"scope,omitempty" enum:"private|public" desc:"private or public."`
	Address   string `json:"address,omitempty" desc:"The address. A private one opens only for the owner, signed in. A public one opens for anybody until expiresAt."`
	ExpiresAt string `json:"expiresAt,omitempty" desc:"When a public address stops opening."`
	Detail    string `json:"detail,omitempty" desc:"The exact error text."`
}
