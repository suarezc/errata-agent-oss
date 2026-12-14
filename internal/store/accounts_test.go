package store

import "testing"

func accountStore(t *testing.T) *Store {
	t.Helper()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestALoginGoesInAndComesBackWhole(t *testing.T) {
	db := accountStore(t)
	if _, err := db.SetNamedAccount("wanderlog.com (alex@example.com)", "wanderlog.com",
		"alex@example.com", "hunter2!"); err != nil {
		t.Fatal(err)
	}
	login, found, err := db.NamedLogin("wanderlog.com (alex@example.com)")
	if err != nil || !found {
		t.Fatalf("NamedLogin = %v, %v", found, err)
	}
	if login.Username != "alex@example.com" || login.Password != "hunter2!" {
		t.Errorf("login = %+v", login)
	}
	if _, found, _ := db.NamedLogin("wanderlog.com"); found {
		t.Error("a name with no login answered with one")
	}

	listed, err := db.ListAccounts()
	if err != nil || len(listed) != 1 {
		t.Fatalf("accounts = %+v, %v", listed, err)
	}
	if listed[0].Host != "wanderlog.com" || listed[0].Username != "alex@example.com" {
		t.Errorf("account = %+v", listed[0])
	}
}

func TestStoringUnderANameOnFileReplacesThatLoginAndANewNameAddsOne(t *testing.T) {
	db := accountStore(t)
	for _, password := range []string{"first", "second"} {
		if _, err := db.SetNamedAccount("wanderlog.com (alex)", "wanderlog.com",
			"alex@example.com", password); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := db.ListAccounts()
	if err != nil || len(listed) != 1 {
		t.Fatalf("the same login was stored twice: %+v, %v", listed, err)
	}
	login, _, err := db.NamedLogin("wanderlog.com (alex)")
	if err != nil {
		t.Fatal(err)
	}
	if login.Password != "second" {
		t.Errorf("password = %q, want the one stored last", login.Password)
	}

	if _, err := db.SetNamedAccount("wanderlog.com (dana)", "wanderlog.com",
		"dana@example.com", "hers"); err != nil {
		t.Fatal(err)
	}
	listed, _ = db.ListAccounts()
	if len(listed) != 2 {
		t.Fatalf("accounts = %+v", listed)
	}
	login, _, _ = db.NamedLogin("wanderlog.com (alex)")
	if login.Username != "alex@example.com" || login.Password != "second" {
		t.Errorf("the first login changed: %+v", login)
	}
}
