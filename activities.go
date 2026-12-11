package main

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"time"
)

// Raw window titles can be private (email subjects, chat names, document
// names), so they are only ever held in memory. A model running inside the app
// turns each one into a general activity label, and only labels are saved.

const (
	unlabeledActivity = "Unlabeled"
	labelInterval     = 2 * time.Minute
	firstLabelDelay   = 20 * time.Second
	labelBatchSize    = 20
	maxTitlesPerRound = 60
	maxPendingTitles  = 5000
	maxCachedLabels   = 5000
	maxTitleRunes     = 200
	maxKnownLabels    = 30
)

const (
	// ActivitiesUpdateEvent tells the dashboard that new labels were saved.
	ActivitiesUpdateEvent = "activities:update"
	// ActivityStatusEvent carries a new ActivityStatus.
	ActivityStatusEvent = "activities:status"
)

// ActivityStatus tells the dashboard what activity labelling is doing.
type ActivityStatus struct {
	// State is "off", "checking", "downloading", "ready" or "error".
	State string `json:"state"`
	// Progress is the share of the one-time download done, from 0 to 1.
	Progress float64 `json:"progress"`
	Message  string  `json:"message"`
}

// activityLabeler names the action and place of window titles, and says
// which apps are web browsers; in the app it is a llama.cpp server.
type activityLabeler interface {
	labelTitles(ctx context.Context, app string, browser bool, titles, knownPlaces []string) ([]activityGuess, error)
	classifyApp(ctx context.Context, app string, titles []string) (appKind, error)
	stop()
}

// These are variables so tests can replace the download and the model process.
var (
	installLocalModel = ensureLocalModel
	startLabeler      = func(ctx context.Context, paths localModelPaths) (activityLabeler, error) {
		return startLlamaServer(ctx, paths)
	}
)

type titleKey struct{ app, title string }

type pendingKey struct{ date, app, title string }

// GetActivityDetails reports whether activity labelling is turned on.
func (t *TrackerService) GetActivityDetails() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.activityEnabled
}

// SetActivityDetails turns activity labelling on or off. Turning it off stops
// any download or labelling in progress and keeps no window titles.
func (t *TrackerService) SetActivityDetails(enabled bool) error {
	if err := updateSettings(func(settings *trackerSettings) { settings.ActivityDetails = &enabled }); err != nil {
		return err
	}
	t.mu.Lock()
	t.activityEnabled = enabled
	if !enabled {
		if t.roundCancel != nil {
			t.roundCancel()
		}
		t.flushPendingAsUnlabeled()
	}
	t.mu.Unlock()
	if !enabled {
		t.setLabelStatus(ActivityStatus{State: "off"})
		return nil
	}
	t.setLabelStatus(ActivityStatus{State: "checking"})
	select {
	case t.wake <- struct{}{}:
	default:
	}
	return nil
}

func loadActivityDetailsSetting() bool {
	settings, err := readSettings()
	if err != nil || settings.ActivityDetails == nil {
		return true
	}
	return *settings.ActivityDetails
}

// GetActivityStatus reports what activity labelling is doing.
func (t *TrackerService) GetActivityStatus() ActivityStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.labelStatus
}

func truncateTitle(title string) string {
	runes := []rune(title)
	if len(runes) > maxTitleRunes {
		return string(runes[:maxTitleRunes])
	}
	return title
}

func addSeconds(target map[string]map[string]int, app, activity string, seconds int) {
	if target[app] == nil {
		target[app] = make(map[string]int)
	}
	target[app][activity] += seconds
}

// recordTitle counts one second of a window title, as its activity if the
// title has been labelled already. Caller holds t.mu.
func (t *TrackerService) recordTitle(app, title string) string {
	if !t.activityEnabled {
		return ""
	}
	if label, ok := t.labels[titleKey{app, title}]; ok {
		addSeconds(t.activities, app, label, 1)
		return label
	}
	key := pendingKey{t.usageDate, app, title}
	if _, ok := t.pending[key]; !ok && len(t.pending) >= maxPendingTitles {
		addSeconds(t.activities, app, unlabeledActivity, 1)
		return unlabeledActivity
	}
	t.pending[key]++
	return ""
}

// applyPending moves the seconds of pending titles that labelFor can name into
// the activity totals of their day. Caller holds t.mu.
func (t *TrackerService) applyPending(labelFor func(pendingKey) (string, bool)) {
	earlierDays := make(map[string]map[string]map[string]int)
	for key, seconds := range t.pending {
		label, ok := labelFor(key)
		if !ok {
			continue
		}
		delete(t.pending, key)
		if key.date == t.usageDate {
			addSeconds(t.activities, key.app, label, seconds)
			continue
		}
		if earlierDays[key.date] == nil {
			earlierDays[key.date] = make(map[string]map[string]int)
		}
		addSeconds(earlierDays[key.date], key.app, label, seconds)
	}
	for date, extra := range earlierDays {
		stats, err := readDailyStats(date)
		if err != nil {
			log.Printf("load usage for %s to add activities: %v", date, err)
			continue
		}
		for app, activities := range extra {
			for activity, seconds := range activities {
				addSeconds(stats.Activities, app, activity, seconds)
			}
		}
		if err := writeDailyStats(date, stats.Apps, stats.Activities); err != nil {
			log.Printf("save activities for %s: %v", date, err)
		}
	}
}

// flushPendingAsUnlabeled keeps the time of titles that were never labelled,
// without keeping the titles. Caller holds t.mu.
func (t *TrackerService) flushPendingAsUnlabeled() {
	t.applyPending(func(pendingKey) (string, bool) { return unlabeledActivity, true })
}

func (t *TrackerService) labelLoop(ctx context.Context) {
	timer := time.NewTimer(firstLabelDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-t.wake:
		}
		t.runLabelRound(ctx)
		timer.Reset(labelInterval)
	}
}

// runLabelRound runs one labelling round that SetActivityDetails can cancel.
func (t *TrackerService) runLabelRound(ctx context.Context) {
	t.mu.Lock()
	if !t.activityEnabled {
		t.mu.Unlock()
		t.setLabelStatus(ActivityStatus{State: "off"})
		return
	}
	roundCtx, cancel := context.WithCancel(ctx)
	t.roundCancel = cancel
	t.mu.Unlock()
	defer func() {
		cancel()
		t.mu.Lock()
		t.roundCancel = nil
		t.mu.Unlock()
	}()
	t.labelPending(roundCtx)
}

func (t *TrackerService) setLabelStatus(status ActivityStatus) {
	t.mu.Lock()
	changed := t.labelStatus != status
	t.labelStatus = status
	t.mu.Unlock()
	if changed && t.app != nil {
		t.app.Event.Emit(ActivityStatusEvent, status)
	}
}

// labelPending installs the model if needed, then labels a round of pending titles.
func (t *TrackerService) labelPending(ctx context.Context) {
	setStatus := func(status ActivityStatus) {
		if ctx.Err() == nil {
			t.setLabelStatus(status)
		}
	}
	lastPercent := -1
	paths, err := installLocalModel(ctx, func(done, total int64) {
		if total <= 0 {
			return
		}
		percent := int(done * 100 / total)
		if percent == lastPercent {
			return
		}
		lastPercent = percent
		setStatus(ActivityStatus{
			State:    "downloading",
			Progress: float64(done) / float64(total),
			Message:  "Downloading the activity model. This happens once and takes about 2.5 GB.",
		})
	})
	switch {
	case ctx.Err() != nil:
		return
	case errors.Is(err, errUnsupportedPlatform):
		setStatus(ActivityStatus{State: "error", Message: "Activity details are not available on this platform."})
		return
	case err != nil:
		log.Printf("install activity model: %v", err)
		setStatus(ActivityStatus{State: "error", Message: "Could not download the activity model. It will try again in a few minutes."})
		return
	}
	setStatus(ActivityStatus{State: "ready"})

	t.mu.Lock()
	titlesByApp := make(map[string][]string)
	seen := make(map[titleKey]bool)
	for key := range t.pending {
		title := titleKey{key.app, key.title}
		if seen[title] || len(seen) >= maxTitlesPerRound {
			continue
		}
		seen[title] = true
		titlesByApp[key.app] = append(titlesByApp[key.app], key.title)
	}
	t.mu.Unlock()
	if len(seen) == 0 {
		return
	}

	// The model only runs while there is a batch to label.
	server, err := startLabeler(ctx, paths)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("start activity model: %v", err)
			setStatus(ActivityStatus{State: "error", Message: "The activity model could not start. It will try again in a few minutes."})
		}
		return
	}
	defer server.stop()

	labeled := make(map[titleKey]string)
	for app, titles := range titlesByApp {
		kind, ok := t.appKind(ctx, server, app, titles)
		if !ok {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		known := t.knownPlaces(app)
		for start := 0; start < len(titles); start += labelBatchSize {
			batch := titles[start:min(start+labelBatchSize, len(titles))]
			prompts := batch
			if kind.Browser {
				// The browser's name in every title would otherwise be taken for the site.
				prompts = make([]string, len(batch))
				for i, title := range batch {
					prompts[i] = stripAppName(title, kind.Name)
				}
			}
			guesses, err := server.labelTitles(ctx, app, kind.Browser, prompts, known)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("label activities for %s: %v", app, err)
				continue
			}
			for i, title := range batch {
				// New places join the known list, so later titles reuse their spelling.
				var label, place string
				if kind.Browser {
					label, place = buildSiteLabel(guesses[i], known, kind.Name)
				} else {
					label, place = buildActivityLabel(guesses[i], known)
				}
				labeled[titleKey{app, title}] = label
				if place != "" && !containsString(known, place) {
					known = append(known, place)
				}
			}
		}
	}
	if len(labeled) == 0 {
		return
	}

	t.mu.Lock()
	if !t.activityEnabled {
		t.mu.Unlock()
		return
	}
	if len(t.labels)+len(labeled) > maxCachedLabels {
		t.labels = make(map[titleKey]string)
	}
	for title, label := range labeled {
		t.labels[title] = label
	}
	t.applyPending(func(key pendingKey) (string, bool) {
		label, ok := t.labels[titleKey{key.app, key.title}]
		return label, ok
	})
	t.mu.Unlock()
	t.emitActivitiesUpdate()
}

// appKind returns what the model said about an app, asking it the first time
// the app is seen and saving the answer. It reports false if the model could
// not answer, so the app's titles wait for a later round.
func (t *TrackerService) appKind(ctx context.Context, server activityLabeler, app string, titles []string) (appKind, bool) {
	t.mu.Lock()
	kind, ok := t.appKinds[app]
	t.mu.Unlock()
	if ok {
		return kind, true
	}
	kind, err := server.classifyApp(ctx, app, titles[:min(kindSampleTitles, len(titles))])
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("classify %s: %v", app, err)
		}
		return appKind{}, false
	}
	kind.Name = strings.TrimSpace(kind.Name)
	t.mu.Lock()
	t.appKinds[app] = kind
	t.mu.Unlock()
	if err := updateSettings(func(settings *trackerSettings) {
		if settings.AppKinds == nil {
			settings.AppKinds = make(map[string]appKind)
		}
		settings.AppKinds[app] = kind
	}); err != nil {
		log.Printf("save app kind for %s: %v", app, err)
	}
	return kind, true
}

// knownPlaces lists the places in an app's labels for today, most used first,
// so the model and buildActivityLabel reuse their spelling.
func (t *TrackerService) knownPlaces(app string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Places that differ only in capitals count as one, spelled as in their most used label.
	seconds := make(map[string]int)
	spelling := make(map[string]string)
	spellingSeconds := make(map[string]int)
	kind := t.appKinds[app]
	for activity, activitySeconds := range t.activities[app] {
		var place string
		if kind.Browser {
			place = browserSite(activity, kind.Name)
			if place == unlabeledActivity || place == unknownSite {
				continue
			}
		} else {
			var ok bool
			if place, ok = placeFromLabel(activity); !ok {
				continue
			}
		}
		key := strings.ToLower(place)
		seconds[key] += activitySeconds
		if _, seen := spelling[key]; !seen || activitySeconds > spellingSeconds[key] {
			spelling[key] = place
			spellingSeconds[key] = activitySeconds
		}
	}
	keys := make([]string, 0, len(seconds))
	for key := range seconds {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if seconds[keys[i]] != seconds[keys[j]] {
			return seconds[keys[i]] > seconds[keys[j]]
		}
		return keys[i] < keys[j]
	})
	if len(keys) > maxKnownLabels {
		keys = keys[:maxKnownLabels]
	}
	known := make([]string, len(keys))
	for i, key := range keys {
		known[i] = spelling[key]
	}
	return known
}

func (t *TrackerService) emitActivitiesUpdate() {
	if t.app != nil {
		t.app.Event.Emit(ActivitiesUpdateEvent, "")
	}
}

func containsString(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
