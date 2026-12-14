package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"errata-agent/internal/google"
	"errata-agent/internal/home"
	"errata-agent/internal/store"
)

const googleUsage = "usage: errata-agent google-login [--as agent|owner] [--scopes calendar,gmail]"

type GoogleLoginOptions struct {
	Identity google.Identity

	Scopes string

	Out io.Writer

	ClientFile string

	Base string
}

func (o GoogleLoginOptions) out() io.Writer {
	if o.Out != nil {
		return o.Out
	}
	return io.Discard
}

func googleLogin(args []string) error {
	flags := flag.NewFlagSet("google-login", flag.ContinueOnError)
	as := flags.String("as", string(google.Agent),
		"whose Google account to sign in: agent (the default) or owner")
	scopes := flags.String("scopes", google.DefaultScopeSets,
		"which scope sets to ask for, comma-separated: calendar, gmail")
	if err := flags.Parse(args); err != nil {
		return errors.New(googleUsage)
	}
	identity, err := google.ParseIdentity(*as)
	if err != nil {
		return err
	}
	db, err := openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = RunGoogleLogin(db, GoogleLoginOptions{
		Identity: identity, Scopes: *scopes, Out: os.Stdout,
	})
	return err
}

// RunGoogleLogin starts a consent and prints its link; the server's callback finishes it.
func RunGoogleLogin(db *store.Store, opts GoogleLoginOptions) (google.Consent, error) {
	identity, err := google.ParseIdentity(string(opts.Identity))
	if err != nil {
		return google.Consent{}, err
	}
	path := opts.ClientFile
	if strings.TrimSpace(path) == "" {
		path = google.ClientFilePath(db.DataDir())
	}
	oauth, found, err := google.ReadOAuthClient(path)
	if err != nil {
		return google.Consent{}, err
	}
	if !found {
		return google.Consent{}, fmt.Errorf(
			"there is no OAuth client at %s — put the Web application client JSON there, "+
				"or name another with %s", path, google.ClientFileEnv)
	}
	scopes, err := google.ScopesFor(opts.Scopes)
	if err != nil {
		return google.Consent{}, err
	}
	base := opts.Base
	if strings.TrimSpace(base) == "" {
		base = home.Base(db)
	}
	consent, err := google.Begin(db, oauth, identity, base, scopes, "", "")
	if err != nil {
		return google.Consent{}, err
	}
	out := opts.out()
	fmt.Fprintf(out, "\nOpen this signed in as %s:\n\n%s\n\n", whoSignsIn(identity), consent.URL)
	fmt.Fprintf(out, "Asking for: %s\n", strings.Join(scopes, " "))
	fmt.Fprintf(out, "Google sends the browser back to %s, and the running server finishes "+
		"the sign-in there.\n", consent.RedirectURI)
	return consent, nil
}

func googleLogout(args []string) error {
	flags := flag.NewFlagSet("google-logout", flag.ContinueOnError)
	as := flags.String("as", string(google.Agent),
		"whose Google account to forget: agent (the default) or owner")
	if err := flags.Parse(args); err != nil {
		return errors.New("usage: errata-agent google-logout [--as agent|owner]")
	}
	identity, err := google.ParseIdentity(*as)
	if err != nil {
		return err
	}
	db, err := openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	removed, err := google.Forget(db, identity)
	if err != nil {
		return err
	}
	if removed == 0 {
		fmt.Printf("Nothing to forget: there was no stored Google credential for the %s.\n",
			identity)
		return nil
	}
	fmt.Printf("Forgotten — %d stored Google credential(s) for the %s removed.\n",
		removed, identity)
	return nil
}

func whoSignsIn(identity google.Identity) string {
	if identity == google.Owner {
		return "the owner's own Google account"
	}
	return "the agent's own Google account"
}
