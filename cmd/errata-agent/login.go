package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

type LoginOptions struct {
	Doer model.Doer

	Issuer string

	Out io.Writer

	Wait func(time.Duration)
}

func (o LoginOptions) wait(d time.Duration) {
	if o.Wait != nil {
		o.Wait(d)
		return
	}
	time.Sleep(d)
}

func RunLogin(ctx context.Context, db *store.Store, opts LoginOptions) (string, error) {
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	start, err := model.StartCodexDeviceLogin(ctx, opts.Doer, opts.Issuer)
	if err != nil {
		return "", fmt.Errorf("OpenAI would not start a sign-in: %w", err)
	}

	fmt.Fprintf(out, "\nOpen %s\nand enter the code:  %s\n\n",
		start.VerificationURL, start.UserCode)
	fmt.Fprintf(out, "Waiting — the code is good for %d minutes.\n",
		start.ExpiresInSeconds/60)

	interval := time.Duration(start.IntervalSeconds) * time.Second
	deadline := time.Now().Add(time.Duration(start.ExpiresInSeconds) * time.Second)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		creds, pending, err := model.PollCodexDeviceLogin(ctx, opts.Doer, opts.Issuer, start)
		if err != nil {
			return "", err
		}
		if !pending {
			if _, err := db.SetProviderKey(
				model.ProviderCodexOAuth, model.CodexOAuthLabel, creds.JSON()); err != nil {
				return "", fmt.Errorf("signed in, but the credential could not be stored: %w", err)
			}
			return creds.AccountID, nil
		}
		if time.Now().After(deadline) {
			return "", errors.New("the code expired before it was entered — run `errata-agent login` again")
		}
		opts.wait(interval)
	}
}

func RunLogout(db *store.Store) (int, error) {
	return db.DeleteProviderKeys(model.ProviderCodexOAuth)
}

type vault struct{ db *store.Store }

func (v vault) Load(provider string) (string, bool) {
	secret, found, err := v.db.ProviderKeySecret(provider)
	if err != nil {
		return "", false
	}
	return secret, found
}

func (v vault) Store(provider, label, secret string) error {
	_, err := v.db.SetProviderKey(provider, label, secret)
	return err
}
