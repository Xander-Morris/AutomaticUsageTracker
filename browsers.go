package main

import (
	"strings"
)

// In a web browser the useful detail is the website, so browser time is
// labelled by site ("LeetCode", "Reddit r/loseit") rather than by action.
// Which apps are browsers is not hard-coded: the model decides once per app,
// from its file name and a few of its window titles, and the answer is saved.

// unknownSite holds browser time whose site could not be named.
const unknownSite = "Other websites"

// appKind is the model's answer about one app.
type appKind struct {
	Browser bool `json:"browser"`
	// Name is the app's product name as it appears in its window titles,
	// such as "Google Chrome".
	Name string `json:"name"`
}

const kindSampleTitles = 5

// titleSeparators come between the parts of a window title, as in
// "Two Sum - LeetCode - Google Chrome".
var titleSeparators = []string{" - ", " — ", " – ", " | "}

// stripAppName removes an app's name, and anything after it, from the end of
// a window title. Edge writes its name with a zero-width space
// ("Microsoft​ Edge"), so those are removed first.
func stripAppName(title, name string) string {
	title = strings.ReplaceAll(title, "​", "")
	name = strings.TrimSpace(strings.ReplaceAll(name, "​", ""))
	if name == "" {
		return strings.TrimSpace(title)
	}
	lowerName := strings.ToLower(name)
	cut := len(title)
	for _, separator := range titleSeparators {
		for end := len(title); ; {
			index := strings.LastIndex(title[:end], separator)
			if index < 0 {
				break
			}
			rest := strings.ToLower(title[index+len(separator):])
			if strings.HasPrefix(rest, lowerName) && (len(rest) == len(lowerName) || rest[len(lowerName)] == ' ') {
				cut = min(cut, index)
			}
			end = index
		}
	}
	title = strings.TrimSpace(title[:cut])
	if strings.EqualFold(title, name) {
		return ""
	}
	return title
}

// sameName compares names ignoring capitals, spacing and zero-width spaces.
func sameName(a, b string) bool {
	clean := func(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, "​", "")), " ") }
	return strings.EqualFold(clean(a), clean(b))
}

// buildSiteLabel turns a guess for a browser tab into a site label. A site
// that matches one of knownSites takes that site's spelling. The browser's own
// name is never a site. It also returns the site it used, or "" for unknownSite.
func buildSiteLabel(guess activityGuess, knownSites []string, browserName string) (string, string) {
	site := cleanPlace(guess.Place)
	if site == "" || sameName(site, browserName) || sameName(site, unknownSite) {
		return unknownSite, ""
	}
	for _, known := range knownSites {
		if sameName(site, known) {
			return known, known
		}
	}
	return site, site
}

// browserSite reads the site from a browser label. Labels saved before
// browsers were labelled by site carry an action ("Browsing: LeetCode"),
// which is dropped; ones with no site, or the browser as their site, count
// as unknownSite.
func browserSite(label, browserName string) string {
	if label == unlabeledActivity {
		return label
	}
	if place, ok := placeFromLabel(label); ok {
		label = place
	} else if containsString(activityActions, label) {
		return unknownSite
	}
	if sameName(label, browserName) {
		return unknownSite
	}
	return label
}

// siteActivities merges each browser's labels into site labels, for reports,
// and lists the browsers. Caller holds t.mu.
func (t *TrackerService) siteActivities(activities map[string]map[string]int) (map[string]map[string]int, []string) {
	browsers := []string{}
	for app, kind := range t.appKinds {
		if kind.Browser {
			browsers = append(browsers, app)
		}
	}
	for _, app := range browsers {
		labels, ok := activities[app]
		if !ok {
			continue
		}
		sites := make(map[string]int, len(labels))
		for label, seconds := range labels {
			sites[browserSite(label, t.appKinds[app].Name)] += seconds
		}
		activities[app] = sites
	}
	return activities, browsers
}

func loadAppKinds() map[string]appKind {
	kinds := make(map[string]appKind)
	settings, err := readSettings()
	if err != nil {
		return kinds
	}
	for app, kind := range settings.AppKinds {
		kinds[app] = kind
	}
	return kinds
}
