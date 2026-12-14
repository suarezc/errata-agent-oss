package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"errata-agent/internal/owner"
	"errata-agent/internal/store"
)

var sharesUsage = `usage: errata-agent shares revoke-public [--dry-run | --apply] [--data dir]

  Lists every public share that has no expiry: the file's title, its artifact
  id, its kind, when the file was made and when the share was made.

  --dry-run  list them and change nothing (the default)
  --apply    revoke each one: set revoked_at on the share and write one
             ` + owner.EventShareRevoked + ` event with the share id and the artifact id.
             No share row and no file is deleted.
  --data     the data directory (default $` + envData + ` or ` + defaultData + `)
`

func sharesCommand(args []string) error { return runShares(args, os.Stdout) }

func runShares(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "revoke-public" {
		fmt.Fprint(os.Stderr, sharesUsage)
		return fmt.Errorf("shares takes one verb: revoke-public")
	}
	flags := flag.NewFlagSet("shares revoke-public", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.Usage = func() { fmt.Fprint(os.Stderr, sharesUsage) }
	data := flags.String("data", env(envData, defaultData), "the data directory")
	dry := flags.Bool("dry-run", false, "list and change nothing")
	apply := flags.Bool("apply", false, "revoke each one")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *dry && *apply {
		return fmt.Errorf("--dry-run and --apply are two different runs; give one")
	}
	db, err := store.Open(*data)
	if err != nil {
		return err
	}
	defer db.Close()

	shares, err := db.PublicForever()
	if err != nil {
		return err
	}
	verb := "would revoke"
	if *apply {
		verb = "revoked"
	}
	for _, share := range shares {
		line := describeShared(db, share)
		if *apply {
			if _, err := owner.Revoke(db, share.ID, "revoke-public"); err != nil {
				return fmt.Errorf("%s: %w", share.ID, err)
			}
		}
		if _, err := fmt.Fprintf(out, "%s %s\n", verb, line); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "%d public share(s) with no expiry; %s %d\n", len(shares), verb, len(shares))
	return err
}

// describeShared names the file a share opens without its key.
func describeShared(db *store.Store, share store.Share) string {
	artifact, err := db.GetArtifact(share.ArtifactID)
	if err != nil {
		return fmt.Sprintf("%s: artifact %s (not on the record), shared %s",
			share.ID, share.ArtifactID, share.CreatedAt)
	}
	kind := string(artifact.Kind)
	if contentType, _ := artifact.Meta["contentType"].(string); strings.TrimSpace(contentType) != "" {
		kind += ", " + contentType
	}
	name := strings.TrimSpace(artifact.Title)
	if path, _ := artifact.Meta["path"].(string); strings.TrimSpace(path) != "" {
		name += " (" + filepath.Base(path) + ")"
	}
	return fmt.Sprintf("%s: %q %s [%s], made %s, shared %s",
		share.ID, name, artifact.ID, kind, artifact.CreatedAt, share.CreatedAt)
}
