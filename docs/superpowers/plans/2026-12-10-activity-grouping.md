# Activity Grouping Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the local model label each window title with an action from a fixed list plus a place, so the same activity in the same place always gets one label.

**Architecture:** The model returns `{action, place}` pairs through a JSON schema. A new file, `activitylabels.go`, holds pure functions that clean the place, match it against the app's existing places (ignoring capital letters and spacing), and build the `Action: Place` label. `labelPending` in `activities.go` passes existing places to the model and builds labels from its answers.

**Tech Stack:** Go 1.27, llama.cpp server (OpenAI-compatible chat endpoint), standard `testing` package.

**Spec:** `docs/superpowers/specs/2026-12-10-activity-grouping-design.md`

## Global Constraints

- Actions, in this order: `Browsing, Reading, Watching, Listening, Coding, Writing, Editing, Gaming, Messaging, Email, Meeting, Shopping, Other`.
- Label format: `Action: Place`, or just `Action` when the place is empty.
- Window titles are never written to disk. Only labels are saved.
- Days already saved are not changed.
- Do not commit: the user has not asked for commits. Leave changes in the working tree.
- Run tests with `go test ./...` from the project root.

## Review Focus

1. **The model returns an action that is not on the list, or in different capitals ("browsing", "Discussing").** Expected: capitals are fixed to match the list; anything not on the list becomes `Other`. Task 1 test `TestBuildActivityLabelNormalisesAction`.
2. **Two titles in one round name the same place with different capitals ("Redscarepod", "redscarepod").** Expected: one label, with the first spelling. Task 2 test `TestLabelPendingMergesPlacesWithinRound`.
3. **The place is blank, only spaces, or only quotes and periods.** Expected: the label is just the action. Task 1 test `TestBuildActivityLabelEmptyPlace`.
4. **A saved label has ": " inside its place, or is an old free-form label ("Discussing executive dysfunction: Redscarepod", "Searching Redscarepod").** Expected: a place is split at the first ": " only; old labels whose part before the first ": " is not on the list give no place. Task 1 test `TestPlaceFromLabel`.
5. **A very long place.** Expected: capped at 40 characters (runes), with trailing spaces trimmed. Task 1 test `TestBuildActivityLabelCapsPlace`.

---

### Task 1: Label building functions

**Files:**
- Create: `activitylabels.go`
- Create: `activitylabels_test.go`

**Interfaces:**
- Produces:
  - `var activityActions = []string{...}`: the 13 actions from Global Constraints, in that order.
  - `type activityGuess struct { Action string \`json:"action"\`; Place string \`json:"place"\` }`
  - `func buildActivityLabel(guess activityGuess, knownPlaces []string) (label string, place string)`: returns the label and the cleaned place it used (`""` when there is none), so callers can add new places to their known list.
  - `func placeFromLabel(label string) (string, bool)`: the place in an `Action: Place` label whose action is on the list.
  - `const maxPlaceRunes = 40`

- [ ] **Step 1: Write the failing tests in `activitylabels_test.go`**

```go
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
```

- [ ] **Step 2: Run the tests to check they fail**

Run: `go test -run "BuildActivityLabel|PlaceFromLabel" .`
Expected: FAIL to build with `undefined: buildActivityLabel`.

- [ ] **Step 3: Implement `activitylabels.go`**

Cleaning a place: collapse runs of whitespace to one space (`strings.Fields`), trim surrounding `"`, `'` and `.`, cap at `maxPlaceRunes` runes, then trim trailing spaces. Matching: compare `strings.ToLower` of the space-collapsed forms; on a match, return the known spelling. Actions match the list with `strings.EqualFold` after trimming spaces.

- [ ] **Step 4: Run the tests to check they pass**

Run: `go test -run "BuildActivityLabel|PlaceFromLabel" .`
Expected: `ok`.

---

### Task 2: Ask the model for action and place, and build labels from its answer

**Files:**
- Modify: `llamaserver.go`: `labelSystemPrompt`, `labelSchema`, `labelTitles`, `requestLabels`; delete `cleanLabel`.
- Modify: `activities.go`: the `activityLabeler` interface, `labelPending` (lines 294-314), `knownActivities` becomes `knownPlaces`.
- Modify: `activities_test.go`: `fakeModelServer` and `TestLabelPendingSavesLabelsNotTitles`.

**Interfaces:**
- Consumes: `activityGuess`, `activityActions`, `buildActivityLabel`, `placeFromLabel` from Task 1.
- Produces:
  - `activityLabeler.labelTitles(ctx context.Context, app string, titles, knownPlaces []string) ([]activityGuess, error)`
  - `func (t *TrackerService) knownPlaces(app string) []string`: places from the app's labels for today, most used first, at most `maxKnownLabels`, without duplicates.

- [ ] **Step 1: Change the fake model and write the failing tests in `activities_test.go`**

Change `fakeModelServer(t, label string)` to `fakeModelServer(t *testing.T, answer func(title string) activityGuess)`. It answers `{"activities":[{"action":…,"place":…}, …]}` with one guess per title from `answer`. It also checks that the request's schema has an `action` enum and that the user message's JSON has an `existingPlaces` key and no `existingLabels` key. Update `TestLabelPendingSavesLabelsNotTitles` to answer `activityGuess{"Coding", "Tracker"}` for every title. It still expects `Coding: Tracker`.

Add:

```go
func TestLabelPendingReusesSavedPlace(t *testing.T) {
	useTempConfig(t)
	stubModel(t, fakeModelServer(t, func(string) activityGuess { return activityGuess{"Browsing", "reddit r/RedScarePod"} }))
	tracker := NewTrackerService()
	tracker.activityEnabled = true
	tracker.usageDate = "2026-12-10"
	addSeconds(tracker.activities, "chrome.exe", "Browsing: Reddit r/redscarepod", 30)
	for _, title := range []string{"executive dysfunction : r/redscarepod", "Search results - r/redscarepod"} {
		tracker.recordTitle("chrome.exe", title)
	}
	tracker.labelPending(context.Background())
	if got := tracker.activities["chrome.exe"]; len(got) != 1 || got["Browsing: Reddit r/redscarepod"] != 32 {
		t.Fatalf("activities = %v", got)
	}
}

func TestLabelPendingMergesPlacesWithinRound(t *testing.T) {
	useTempConfig(t)
	places := map[string]string{"a": "Redscarepod", "b": "redscarepod"}
	stubModel(t, fakeModelServer(t, func(title string) activityGuess { return activityGuess{"Browsing", places[title]} }))
	tracker := NewTrackerService()
	tracker.activityEnabled = true
	tracker.usageDate = "2026-12-10"
	tracker.recordTitle("chrome.exe", "a")
	tracker.recordTitle("chrome.exe", "b")
	tracker.labelPending(context.Background())
	// Pending titles are unordered, so either spelling may come first.
	got := tracker.activities["chrome.exe"]
	if len(got) != 1 || got["Browsing: Redscarepod"]+got["Browsing: redscarepod"] != 2 {
		t.Fatalf("activities = %v", got)
	}
}
```

- [ ] **Step 2: Run the tests to check they fail**

Run: `go test -run LabelPending .`
Expected: FAIL to build, because `labelTitles` still returns `[]string`.

- [ ] **Step 3: Update `llamaserver.go`**

- `labelSchema`: `{"type":"object","properties":{"activities":{"type":"array","items":{"type":"object","properties":{"action":{"type":"string","enum":[<activityActions>]},"place":{"type":"string"}},"required":["action","place"]}}},"required":["activities"]}`. Build the enum from `activityActions` so the two never drift apart.
- The user message's JSON key `existingLabels` becomes `existingPlaces`.
- `labelSystemPrompt` must say, in this order:
  1. For each window title, give the action (one word from the list) and the place.
  2. The place is the website, project, game or community. For Reddit, it is "Reddit r/<subreddit>". For other websites, it is the site name. It is never the title or topic of a post, thread, video, page or search.
  3. Reading or scrolling through a discussion is Browsing or Reading, not posting or discussing.
  4. Use an empty place for email, chats and anything private: people's names, message or email contents or subjects, account or order numbers, personal document names.
  5. Reuse an existing place, spelled exactly the same, whenever it is the same place.
  6. Return exactly one entry per title, in the same order as the titles.

  Examples to include: `Browsing / Reddit r/redscarepod`, `Watching / YouTube`, `Coding / AutomaticUsageTracker`, `Email / ""`, `Messaging / ""`.
- `requestLabels` and `labelTitles` return `[]activityGuess`. The retry-one-at-a-time fallback is unchanged. Delete `cleanLabel`; `buildActivityLabel` now does the cleaning.

- [ ] **Step 4: Update `activities.go`**

- The `activityLabeler` interface uses the new `labelTitles` signature.
- `knownActivities` is renamed to `knownPlaces`. It reads `placeFromLabel` from each of the app's labels for today, sorted by seconds, most first, and drops duplicates (case-insensitive).
- In `labelPending`, replace `labeled[...] = labels[i]` with `label, place := buildActivityLabel(guesses[i], known)`. When `place != ""` and it is not in `known`, append it, so later batches and titles in the same round reuse its spelling.

- [ ] **Step 5: Run all tests to check they pass**

Run: `go test ./...`
Expected: `ok  	changeme`, with no failures.

- [ ] **Step 6: Run vet and check formatting**

Run: `go vet . ; gofmt -l .`
Expected: no output from either.

---

### Task 3: Rebuild and check with the real model

**Files:** none changed.

- [ ] **Step 1: Quit the running app from the tray, then build**

Follow `docs/RebuildingApplication.md`: `wails3 task build`, then `git checkout -- wails_windows_amd64.syso`.
Expected: the build finishes and `bin/automaticusagetracker.exe` has a new modified time.

- [ ] **Step 2: Hand over to the user**

Start the new executable and ask the user to browse a subreddit for a few minutes. Labelling runs about every 2 minutes. They should then open the browser's activity details and confirm that new rows look like `Browsing: Reddit r/<name>`, with one row per place. Old rows from before the update stay as they are.
