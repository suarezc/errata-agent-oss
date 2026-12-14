package home

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/store"
)

func opened(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestTheKeyIsMadeOnceAndKept(t *testing.T) {
	db := opened(t)
	first, err := Key(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != KeyBytes*2 {
		t.Errorf("the key is %q, want %d hex characters", first, KeyBytes*2)
	}
	again, err := Key(db)
	if err != nil {
		t.Fatal(err)
	}
	if again != first {
		t.Errorf("the key changed from %s to %s", first, again)
	}

	other, err := Key(opened(t))
	if err != nil {
		t.Fatal(err)
	}
	if other == first {
		t.Error("two data directories were given the same homepage key")
	}
}

func TestTheAddressPrefersThePublicOne(t *testing.T) {
	db := opened(t)
	t.Setenv(whatsapp.EnvPublicURL, "")
	t.Setenv("ERRATA_AGENT_HOST", "0.0.0.0")
	if base := Base(db); !strings.HasPrefix(base, "http://"+browser.LocalHost()+":") {
		t.Errorf("with nothing else known, the address is %q", base)
	}
	if err := db.SetSetting(whatsapp.SettingPublicURL,
		"https://words-words.trycloudflare.com/"); err != nil {
		t.Fatal(err)
	}
	if base := Base(db); base != "https://words-words.trycloudflare.com" {
		t.Errorf("the stored public address gave %q", base)
	}

	t.Setenv(whatsapp.EnvPublicURL, "https://from-the-env.example")
	if base := Base(db); base != "https://from-the-env.example" {
		t.Errorf("the environment's address gave %q", base)
	}
	if url := URL(db); !strings.HasPrefix(url, "https://from-the-env.example/home/") {
		t.Errorf("the homepage is at %q", url)
	}
}

func TestALinkWithNothingOnItIsNotKept(t *testing.T) {
	db := opened(t)
	kept, err := SetLinks(db, []Link{
		{Title: "The test site", URL: "https://testsite.errata.example/"},
		{Title: "", URL: "https://nowhere.example/"},
		{Title: "Nowhere", URL: ""},
		{Title: "Not an address", URL: "just some words"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 || kept[0].URL != "https://testsite.errata.example/" {
		t.Fatalf("the links kept are %+v", kept)
	}
	if read := Links(db); len(read) != 1 || read[0].Title != "The test site" {
		t.Errorf("the links read back are %+v", read)
	}

	if err := db.SetSetting(SettingLinks, "{not json"); err != nil {
		t.Fatal(err)
	}
	if read := Links(db); len(read) != 0 {
		t.Errorf("a setting that is not a list read as %+v", read)
	}
}

func TestALoopbackBindPutsTheHomepageOnLoopback(t *testing.T) {
	t.Setenv("ERRATA_AGENT_PUBLIC_URL", "")
	t.Setenv("ERRATA_AGENT_HOST", "127.0.0.1")
	t.Setenv("ERRATA_AGENT_PORT", "3986")
	if got := Base(nil); got != "http://127.0.0.1:3986" {
		t.Errorf("Base with a loopback bind = %q, want http://127.0.0.1:3986", got)
	}
	t.Setenv("ERRATA_AGENT_HOST", "0.0.0.0")
	if got := Base(nil); strings.HasPrefix(got, "http://127.") || strings.HasPrefix(got, "http://0.0.0.0") {
		t.Errorf("Base with an open bind = %q, want the LAN address", got)
	}
}
