package main

import (
	"strings"
	"testing"
)

func TestBuildActivityLabelReusesKnownSpelling(t *testing.T) {
	label, place := buildActivityLabel(activityGuess{"Browsing", "  reddit   R/RedScarePod "}, []string{"Reddit r/redscarepod"})
	if label != "Browsing: Reddit r/redscarepod" || place != "Reddit r/redscarepod" {
		t.Fatalf("got %q, %q", label, place)
	}
}

func TestBuildActivityLabelNewPlace(t *testing.T) {
	label, place := buildActivityLabel(activityGuess{"Watching", `"YouTube".`}, nil)
	if label != "Watching: YouTube" || place != "YouTube" {
		t.Fatalf("got %q, %q", label, place)
	}
}

func TestBuildActivityLabelNormalisesAction(t *testing.T) {
	for action, want := range map[string]string{"browsing": "Browsing", " EMAIL ": "Email", "Discussing": "Other", "": "Other"} {
		if label, _ := buildActivityLabel(activityGuess{action, ""}, nil); label != want {
			t.Errorf("action %q: label %q, want %q", action, label, want)
		}
	}
}

func TestBuildActivityLabelEmptyPlace(t *testing.T) {
	for _, place := range []string{"", "   ", `"."`} {
		if label, used := buildActivityLabel(activityGuess{"Email", place}, nil); label != "Email" || used != "" {
			t.Errorf("place %q: got %q, %q", place, label, used)
		}
	}
}

func TestBuildActivityLabelCapsPlace(t *testing.T) {
	_, place := buildActivityLabel(activityGuess{"Coding", strings.Repeat("a", 39) + " bcdef"}, nil)
	if place != strings.Repeat("a", 39) {
		t.Fatalf("place = %q", place)
	}
}

func TestPlaceFromLabel(t *testing.T) {
	cases := map[string]string{
		"Browsing: Reddit r/redscarepod": "Reddit r/redscarepod",
		"Reading: Docs: Go":              "Docs: Go",
	}
	for label, want := range cases {
		if got, ok := placeFromLabel(label); !ok || got != want {
			t.Errorf("%q: got %q, %v", label, got, ok)
		}
	}
	for _, label := range []string{"Email", "Searching Redscarepod", "Discussing executive dysfunction: Redscarepod", "Unlabeled", "Browsing: "} {
		if got, ok := placeFromLabel(label); ok {
			t.Errorf("%q: got place %q", label, got)
		}
	}
}
