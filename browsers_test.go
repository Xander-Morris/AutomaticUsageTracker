package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStripAppName(t *testing.T) {
	cases := []struct{ title, name, want string }{
		{"Two Sum - LeetCode - Google Chrome", "Google Chrome", "Two Sum - LeetCode"},
		{"NeetCode - google chrome", "Google Chrome", "NeetCode"},
		{"Docs and 3 more pages - Personal - Microsoft​ Edge", "Microsoft Edge", "Docs and 3 more pages - Personal"},
		{"MDN Web Docs — Mozilla Firefox Private Browsing", "Mozilla Firefox", "MDN Web Docs"},
		{"Google Chrome", "Google Chrome", ""},
		{"Chrome Web Store - Google Chrome", "Chrome", "Chrome Web Store - Google Chrome"},
		{"Opera News - Opera", "Opera", "Opera News"},
		{"Operations dashboard - Opera", "Opera", "Operations dashboard"},
		{"untitled", "", "untitled"},
	}
	for _, c := range cases {
		if got := stripAppName(c.title, c.name); got != c.want {
			t.Errorf("stripAppName(%q, %q) = %q, want %q", c.title, c.name, got, c.want)
		}
	}
}

func TestBuildSiteLabel(t *testing.T) {
	known := []string{"LeetCode", "Reddit r/loseit"}
	cases := map[string]string{
		"leetcode":          "LeetCode",
		" reddit  R/LOSEIT": "Reddit r/loseit",
		"NeetCode":          "NeetCode",
		"Google Chrome":     unknownSite,
		"google  chrome":    unknownSite,
		"":                  unknownSite,
	}
	for guess, want := range cases {
		if label, _ := buildSiteLabel(activityGuess{"Browsing", guess}, known, "Google Chrome"); label != want {
			t.Errorf("site %q: label %q, want %q", guess, label, want)
		}
	}
}

func TestBrowserSiteReadsOldLabels(t *testing.T) {
	cases := map[string]string{
		"Browsing: Reddit r/loseit": "Reddit r/loseit",
		"Coding: Google Chrome":     unknownSite,
		"Email":                     unknownSite,
		"LeetCode":                  "LeetCode",
		unlabeledActivity:           unlabeledActivity,
	}
	for label, want := range cases {
		if got := browserSite(label, "Google Chrome"); got != want {
			t.Errorf("%q: got %q, want %q", label, got, want)
		}
	}
}

func TestLabelPendingLabelsBrowserTabsBySite(t *testing.T) {
	useTempConfig(t)
	var mu sync.Mutex
	var sent []string
	stubModel(t, fakeModelServer(t, func(title string) activityGuess {
		mu.Lock()
		sent = append(sent, title)
		mu.Unlock()
		switch {
		case strings.Contains(title, "LeetCode"):
			return activityGuess{"Coding", "LeetCode"}
		case strings.Contains(title, "NeetCode"):
			return activityGuess{"Watching", "NeetCode"}
		case strings.Contains(title, "Two Sum"):
			return activityGuess{"Coding", "Code.exe"}
		}
		return activityGuess{"Browsing", "Google Chrome"}
	}, "chrome.exe"))

	tracker := NewTrackerService()
	tracker.activityEnabled = true
	tracker.usageDate = dateKey(time.Now())
	tracker.usage["chrome.exe"] = 60
	// Time labelled before browsers were labelled by site.
	addSeconds(tracker.activities, "chrome.exe", "Browsing: Google Chrome", 40)
	addSeconds(tracker.activities, "chrome.exe", "Browsing: LeetCode", 5)
	for _, title := range []string{"Two Sum - LeetCode - Google Chrome", "NeetCode 150 - NeetCode - Google Chrome", "New Tab - Google Chrome"} {
		for range 5 {
			tracker.recordTitle("chrome.exe", title)
		}
	}
	tracker.recordTitle("Code.exe", "Two Sum - tracker - Visual Studio Code")

	tracker.labelPending(context.Background())

	for _, title := range sent {
		if strings.Contains(title, "Google Chrome") {
			t.Errorf("browser name sent to the model: %q", title)
		}
	}
	got := tracker.activities["chrome.exe"]
	if got["LeetCode"] != 5 || got["NeetCode"] != 5 || got[unknownSite] != 5 {
		t.Fatalf("chrome activities = %v", got)
	}
	if got := tracker.activities["Code.exe"]; got["Coding: Code.exe"] != 1 {
		t.Fatalf("other apps keep action labels: %v", got)
	}
	if kinds := loadAppKinds(); !kinds["chrome.exe"].Browser || kinds["Code.exe"].Browser {
		t.Fatalf("saved kinds = %v", kinds)
	}

	report := tracker.GetStats()
	want := map[string]int{"LeetCode": 10, "NeetCode": 5, unknownSite: 45}
	if sites := report.Activities["chrome.exe"]; len(sites) != len(want) {
		t.Fatalf("report sites = %v", sites)
	} else {
		for site, seconds := range want {
			if sites[site] != seconds {
				t.Fatalf("report sites = %v", sites)
			}
		}
	}
	if len(report.WebBrowsers) != 1 || report.WebBrowsers[0] != "chrome.exe" {
		t.Fatalf("web browsers = %v", report.WebBrowsers)
	}
}
