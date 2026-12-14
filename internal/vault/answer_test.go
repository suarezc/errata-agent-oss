package vault

import (
	"errors"
	"strings"
	"testing"
)

func TestAFormPostedWithNoFieldsIsNotAnAnswerAndTheLinkStaysOpen(t *testing.T) {
	v := vaultUnder(t)
	request, err := v.Request(Ask{Kind: KindLogin, Name: "regmovies.com", Site: "regmovies.com",
		Fields: []string{"username", "password"}})
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimPrefix(request.Link(""), AskPath)
	for _, empty := range []map[string]string{{}, {"username": " ", "password": ""}} {
		if _, given, err := v.Answer(key, empty); !errors.Is(err, ErrEmpty) || len(given) != 0 {
			t.Fatalf("an empty form = %v %v, want ErrEmpty", given, err)
		}
		if _, open := v.ByKey(key); !open {
			t.Fatal("an empty form spent the link")
		}
	}
	if v.Has(KindLogin, "regmovies.com", "password") {
		t.Fatal("an empty form put a login on file")
	}
	if _, given, err := v.Answer(key, map[string]string{"username": "me@example.com", "password": "pw-1"}); err != nil ||
		len(given) != 2 {
		t.Fatalf("the filled form = %v %v", given, err)
	}
	if _, open := v.ByKey(key); open {
		t.Fatal("the filled form left the link open")
	}
}
