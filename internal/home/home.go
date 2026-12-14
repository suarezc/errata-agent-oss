package home

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"errata-agent/internal/browser"
	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/store"
)

const (
	SettingKey = "home.key"

	SettingLinks = "home.links"
)

const envPort = "ERRATA_AGENT_PORT"

const defaultPort = 3839

const KeyBytes = 16

type Link struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

func Key(db *store.Store) (string, error) {
	if db == nil {
		return "", fmt.Errorf("no store to keep the homepage key in")
	}
	if value, found, err := db.Setting(SettingKey); err != nil {
		return "", err
	} else if key := strings.TrimSpace(value); found && key != "" {
		return key, nil
	}
	raw := make([]byte, KeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := hex.EncodeToString(raw)
	if err := db.SetSetting(SettingKey, key); err != nil {
		return "", err
	}
	return key, nil
}

func Base(db *store.Store) string {
	if address := clean(os.Getenv(whatsapp.EnvPublicURL)); address != "" {
		return address
	}
	if db != nil {
		if value, found, err := db.Setting(whatsapp.SettingPublicURL); err == nil && found {
			if address := clean(value); address != "" {
				return address
			}
		}
	}

	host := strings.TrimSpace(os.Getenv(envHost))
	if host == "" {
		host = "127.0.0.1"
	}
	if isLoopback(host) {
		return fmt.Sprintf("http://%s:%d", host, port())
	}
	return fmt.Sprintf("http://%s:%d", browser.LocalHost(), port())
}

const envHost = "ERRATA_AGENT_HOST"

func isLoopback(host string) bool {
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "::1" || strings.HasPrefix(host, "127.")
}

func URL(db *store.Store) string {
	key, err := Key(db)
	if err != nil || key == "" {
		return ""
	}
	return Base(db) + "/home/" + key
}

func Links(db *store.Store) []Link {
	if db == nil {
		return nil
	}
	value, found, err := db.Setting(SettingLinks)
	if err != nil || !found || strings.TrimSpace(value) == "" {
		return nil
	}
	var links []Link
	if json.Unmarshal([]byte(value), &links) != nil {
		return nil
	}
	return usable(links)
}

func SetLinks(db *store.Store, links []Link) ([]Link, error) {
	if db == nil {
		return nil, fmt.Errorf("no store to keep the homepage links in")
	}
	kept := usable(links)
	raw, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	if err := db.SetSetting(SettingLinks, string(raw)); err != nil {
		return nil, err
	}
	return kept, nil
}

func usable(links []Link) []Link {
	out := []Link{}
	for _, link := range links {
		title, address := strings.TrimSpace(link.Title), strings.TrimSpace(link.URL)
		if title == "" || address == "" {
			continue
		}
		if parsed, err := url.Parse(address); err != nil || parsed.Host == "" {
			continue
		}
		out = append(out, Link{Title: title, URL: address})
	}
	return out
}

func clean(raw string) string { return strings.TrimRight(strings.TrimSpace(raw), "/") }

func port() int {
	if raw := strings.TrimSpace(os.Getenv(envPort)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return defaultPort
}
