package main

import (
	"strings"
	"unicode/utf8"
)

// An activity label is an action from a fixed list plus the place it happens,
// such as "Browsing: Reddit r/redscarepod". Fixing both parts means the same
// activity in the same place always gets the same label, so its time adds up
// in one row instead of spreading over many near-duplicates.

var activityActions = []string{
	"Browsing", "Reading", "Watching", "Listening", "Coding", "Writing", "Editing",
	"Gaming", "Messaging", "Email", "Meeting", "Shopping", "Other",
}

const maxPlaceRunes = 40

// activityGuess is the model's answer for one window title.
type activityGuess struct {
	Action string `json:"action"`
	Place  string `json:"place"`
}

func normaliseAction(action string) (string, bool) {
	action = strings.TrimSpace(action)
	for _, known := range activityActions {
		if strings.EqualFold(action, known) {
			return known, true
		}
	}
	return "Other", false
}

func cleanPlace(place string) string {
	place = strings.Join(strings.Fields(place), " ")
	place = strings.Trim(place, `"'. `)
	if utf8.RuneCountInString(place) > maxPlaceRunes {
		place = string([]rune(place)[:maxPlaceRunes])
	}
	return strings.TrimSpace(place)
}

// buildActivityLabel turns a guess into a label. A place that matches one of
// knownPlaces, ignoring capitals and spacing, takes that place's spelling. It
// also returns the place it used, or "" when the label has none.
func buildActivityLabel(guess activityGuess, knownPlaces []string) (string, string) {
	action, _ := normaliseAction(guess.Action)
	place := cleanPlace(guess.Place)
	if place == "" {
		return action, ""
	}
	for _, known := range knownPlaces {
		if strings.EqualFold(place, strings.Join(strings.Fields(known), " ")) {
			place = known
			break
		}
	}
	return action + ": " + place, place
}

// placeFromLabel reads the place from an "Action: Place" label whose action
// is on the list. Older free-form labels give no place.
func placeFromLabel(label string) (string, bool) {
	action, place, found := strings.Cut(label, ": ")
	if !found || !containsString(activityActions, action) {
		return "", false
	}
	place = strings.TrimSpace(place)
	return place, place != ""
}
