package runner

import (
	"reflect"
	"testing"
	"time"
)

func TestATrailKeepsEveryURLTheStepSawAndNothingElse(t *testing.T) {
	trail := &Trail{}
	now := time.Now()
	trail.Touch("https://hostelworld.com/booking/sign-in", now)
	trail.Touch("https://hostelworld.com/booking/sign-in", now)
	trail.TouchAll("see https://sunrise-deals.example/go and https://evil.example/x", now)
	trail.Touch("not a url", now)
	trail.Touch("https://hostelworld.com/booking/sign-in", now)

	if got := trail.Last(); got != "https://hostelworld.com/booking/sign-in" {
		t.Errorf("last = %q", got)
	}

	want := []string{
		"https://hostelworld.com/booking/sign-in",
		"https://evil.example/x",
		"https://sunrise-deals.example/go",
	}
	got := []string{}
	for _, source := range trail.Take() {
		got = append(got, source.URL)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sources = %v, want %v", got, want)
	}

	trail.Touch("https://hostelworld.com/confirmation", now)
	if after := trail.Take(); len(after) != 1 ||
		after[0].URL != "https://hostelworld.com/confirmation" {
		t.Errorf("the second artifact's sources = %+v", after)
	}
}

func TestANilTrailSaysNothing(t *testing.T) {
	var none *Trail
	none.Touch("https://hostelworld.com/", time.Now())
	none.TouchAll("https://hostelworld.com/x", time.Now())
	if none.Take() != nil || none.Last() != "" {
		t.Error("a nil trail went somewhere")
	}
}
