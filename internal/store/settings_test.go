package store

import "testing"

func TestASettingIsWrittenInPlace(t *testing.T) {
	s := openTestStore(t)

	if value, found, err := s.Setting("whatsapp.public_url"); err != nil || found || value != "" {
		t.Fatalf("an unset key = %q, %v, %v", value, found, err)
	}
	if err := s.SetSetting("whatsapp.public_url", "https://first.example"); err != nil {
		t.Fatal(err)
	}
	if value, found, err := s.Setting("whatsapp.public_url"); err != nil || !found || value != "https://first.example" {
		t.Fatalf("the setting = %q, %v, %v", value, found, err)
	}
	if err := s.SetSetting("whatsapp.public_url", "https://second.example"); err != nil {
		t.Fatal(err)
	}
	value, found, err := s.Setting("whatsapp.public_url")
	if err != nil || !found || value != "https://second.example" {
		t.Fatalf("the rewritten setting = %q, %v, %v", value, found, err)
	}

	var rows int
	if err := s.q.QueryRow("SELECT count(*) FROM settings WHERE key = ?",
		"whatsapp.public_url").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Errorf("settings rows = %d", rows)
	}
	if err := s.SetSetting("  ", "anything"); err == nil {
		t.Error("a setting with no key was stored")
	}
}
