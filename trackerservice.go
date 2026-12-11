package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type AppStat struct {
	Date    string `json:"date"`
	AppName string `json:"appName"`
	Seconds int    `json:"seconds"`
	// Activity is the labelled activity for this second, or empty while its
	// window title is waiting to be labelled.
	Activity string `json:"activity"`
}

// DailyStats is one day's saved usage. Older files also hold a "windows" map of
// raw window titles; it is no longer read and is dropped when the day is rewritten.
type DailyStats struct {
	Date       string                    `json:"date"`
	Apps       map[string]int            `json:"apps"`
	Activities map[string]map[string]int `json:"activities,omitempty"`
}

type UsageReport struct {
	Apps       map[string]int            `json:"apps"`
	Activities map[string]map[string]int `json:"activities"`
	// WebBrowsers are the apps whose activities are websites.
	WebBrowsers []string `json:"webBrowsers"`
}

type TrackerService struct {
	app         *application.App
	cancel      context.CancelFunc
	loops       sync.WaitGroup
	mu          sync.Mutex
	usage       map[string]int
	activities  map[string]map[string]int
	pending     map[pendingKey]int
	labels      map[titleKey]string
	appKinds    map[string]appKind
	labelStatus ActivityStatus
	// activityEnabled is the "Activity details" preference.
	activityEnabled bool
	roundCancel     context.CancelFunc
	wake            chan struct{}
	usageDate       string
	startAtLogin    bool
}

func NewTrackerService() *TrackerService {
	return &TrackerService{
		usage:       make(map[string]int),
		activities:  make(map[string]map[string]int),
		pending:     make(map[pendingKey]int),
		labels:      make(map[titleKey]string),
		appKinds:    make(map[string]appKind),
		labelStatus: ActivityStatus{State: "checking"},
		wake:        make(chan struct{}, 1),
	}
}

// ServiceStartup is automatically called by Wails v3 when the app starts
func (t *TrackerService) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	t.app = application.Get()
	t.initializeLaunchAtLogin()
	today := dateKey(time.Now())
	saved, err := readDailyStats(today)
	if err != nil {
		log.Printf("load daily usage: %v", err)
	}
	activityEnabled := loadActivityDetailsSetting()
	appKinds := loadAppKinds()
	t.mu.Lock()
	t.activityEnabled = activityEnabled
	t.appKinds = appKinds
	if !activityEnabled {
		t.labelStatus = ActivityStatus{State: "off"}
	}
	t.usageDate = today
	t.usage = saved.Apps
	t.activities = saved.Activities
	t.mu.Unlock()
	loopCtx, cancel := context.WithCancel(ctx)
	t.cancel = cancel
	t.loops.Add(2)
	go func() {
		defer t.loops.Done()
		t.trackLoop(loopCtx)
	}()
	go func() {
		defer t.loops.Done()
		t.labelLoop(loopCtx)
	}()
	return nil
}

// trackerSettings is saved as settings.json. A nil field has never been set.
type trackerSettings struct {
	StartAtLogin    *bool `json:"startAtLogin,omitempty"`
	ActivityDetails *bool `json:"activityDetails,omitempty"`
	// AppKinds is what the model said about each app it has seen.
	AppKinds map[string]appKind `json:"appKinds,omitempty"`
}

func (t *TrackerService) initializeLaunchAtLogin() {
	enabled, configured, err := readLaunchAtLogin()
	if err != nil {
		log.Printf("load tracker settings: %v", err)
		configured = false
	}
	if !configured {
		enabled = true
		if err := writeLaunchAtLogin(enabled); err != nil {
			log.Printf("save default tracker settings: %v", err)
		}
	}

	t.mu.Lock()
	t.startAtLogin = enabled
	t.mu.Unlock()
	if t.app.Env.Info().Debug {
		return
	}

	if enabled {
		err = t.app.Autostart.EnableWithOptions(application.AutostartOptions{
			Arguments: []string{"--background"},
		})
	} else {
		err = t.app.Autostart.Disable()
	}
	if err != nil {
		log.Printf("configure launch at login: %v", err)
	}
}

// GetLaunchAtLogin reports the user's saved launch-at-login preference.
func (t *TrackerService) GetLaunchAtLogin() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.startAtLogin
}

// CanConfigureLaunchAtLogin prevents a dev build from registering a temporary executable.
func (t *TrackerService) CanConfigureLaunchAtLogin() bool {
	return !t.app.Env.Info().Debug
}

// SetLaunchAtLogin changes the launch-at-login preference and OS registration.
func (t *TrackerService) SetLaunchAtLogin(enabled bool) error {
	if t.app.Env.Info().Debug {
		return fmt.Errorf("launch-at-login can only be configured from the installed app")
	}
	t.mu.Lock()
	previous := t.startAtLogin
	t.mu.Unlock()
	if err := writeLaunchAtLogin(enabled); err != nil {
		return err
	}
	if enabled {
		if err := t.app.Autostart.EnableWithOptions(application.AutostartOptions{
			Arguments: []string{"--background"},
		}); err != nil {
			_ = writeLaunchAtLogin(previous)
			return err
		}
	} else if err := t.app.Autostart.Disable(); err != nil {
		_ = writeLaunchAtLogin(previous)
		return err
	}
	t.mu.Lock()
	t.startAtLogin = enabled
	t.mu.Unlock()
	return nil
}

func launchSettingsPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "AutomaticUsageTracker", "settings.json"), nil
}

func readSettings() (trackerSettings, error) {
	var settings trackerSettings
	path, err := launchSettingsPath()
	if err != nil {
		return settings, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	err = json.Unmarshal(data, &settings)
	return settings, err
}

var settingsMu sync.Mutex

// updateSettings changes one preference and keeps the others as saved.
func updateSettings(change func(*trackerSettings)) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	path, err := launchSettingsPath()
	if err != nil {
		return err
	}
	settings, err := readSettings()
	if err != nil {
		settings = trackerSettings{}
	}
	change(&settings)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func readLaunchAtLogin() (enabled, configured bool, err error) {
	settings, err := readSettings()
	if err != nil {
		return false, false, err
	}
	if settings.StartAtLogin == nil {
		return false, false, nil
	}
	return *settings.StartAtLogin, true, nil
}

func writeLaunchAtLogin(enabled bool) error {
	return updateSettings(func(settings *trackerSettings) { settings.StartAtLogin = &enabled })
}

// ServiceShutdown cleans up the background goroutine when the app closes
func (t *TrackerService) ServiceShutdown() error {
	if t.cancel != nil {
		t.cancel()
	}
	t.loops.Wait()
	t.mu.Lock()
	t.flushPendingAsUnlabeled()
	t.mu.Unlock()
	return t.persistDailyUsage()
}

func (t *TrackerService) trackLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	persistTicker := time.NewTicker(10 * time.Second)
	defer persistTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-persistTicker.C:
			t.rolloverIfNeeded(dateKey(time.Now()))
			if err := t.persistDailyUsage(); err != nil {
				log.Printf("save daily usage: %v", err)
			}
		case <-ticker.C:
			if isUserIdle(5 * time.Minute) {
				continue
			}

			activeApp, windowTitle := getActiveWindowProcess()
			if activeApp == "" {
				continue
			}
			appName := filepath.Base(activeApp)
			today := dateKey(time.Now())
			t.rolloverIfNeeded(today)

			t.mu.Lock()
			t.usage[appName]++
			activity := ""
			if windowTitle != "" {
				activity = t.recordTitle(appName, truncateTitle(windowTitle))
			}
			currentTotal := t.usage[appName]
			usageDate := t.usageDate
			t.mu.Unlock()

			// Push live update to the frontend via Wails Events
			t.app.Event.Emit("usage:update", AppStat{
				Date:     usageDate,
				AppName:  appName,
				Seconds:  currentTotal,
				Activity: activity,
			})
		}
	}
}

func (t *TrackerService) rolloverIfNeeded(today string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.usageDate == today {
		return
	}
	if t.usageDate != "" {
		if err := writeDailyStats(t.usageDate, t.usage, t.activities); err != nil {
			log.Printf("save daily usage for %s: %v", t.usageDate, err)
		}
	}
	saved, err := readDailyStats(today)
	if err != nil {
		log.Printf("load daily usage for %s: %v", today, err)
	}
	t.usageDate = today
	t.usage = saved.Apps
	t.activities = saved.Activities
}

// persistDailyUsage saves today's totals. The write happens under the lock so a
// save can never race a rollover or labelling round writing the same file.
func (t *TrackerService) persistDailyUsage() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.usageDate == "" {
		return nil
	}
	return writeDailyStats(t.usageDate, t.usage, t.activities)
}

func copyActivities(source map[string]map[string]int) map[string]map[string]int {
	result := make(map[string]map[string]int, len(source))
	for app, activities := range source {
		result[app] = copyUsage(activities)
	}
	return result
}

func dateKey(date time.Time) string {
	return date.Format("2006-01-02")
}

func copyUsage(usage map[string]int) map[string]int {
	copyMap := make(map[string]int, len(usage))
	for app, seconds := range usage {
		copyMap[app] = seconds
	}
	return copyMap
}

func dailyUsageDirectory() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "AutomaticUsageTracker", "usage"), nil
}

func emptyDailyStats() DailyStats {
	return DailyStats{Apps: map[string]int{}, Activities: map[string]map[string]int{}}
}

func readDailyStats(date string) (DailyStats, error) {
	dir, err := dailyUsageDirectory()
	if err != nil {
		return emptyDailyStats(), err
	}
	data, err := os.ReadFile(filepath.Join(dir, date+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return emptyDailyStats(), nil
	}
	if err != nil {
		return emptyDailyStats(), err
	}
	var stats DailyStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return emptyDailyStats(), err
	}
	if stats.Date != date || stats.Apps == nil {
		return emptyDailyStats(), nil
	}
	if stats.Activities == nil {
		stats.Activities = make(map[string]map[string]int)
	}
	return stats, nil
}

func writeDailyStats(date string, usage map[string]int, activities map[string]map[string]int) error {
	dir, err := dailyUsageDirectory()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(DailyStats{Date: date, Apps: usage, Activities: activities}, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".usage-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, filepath.Join(dir, date+".json"))
}

// GetStats reloads today's persisted data before returning the current report.
func (t *TrackerService) GetStats() UsageReport {
	today := dateKey(time.Now())
	t.rolloverIfNeeded(today)
	saved, err := readDailyStats(today)
	if err != nil {
		log.Printf("load daily usage for dashboard: %v", err)
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	for appName, seconds := range saved.Apps {
		if seconds > t.usage[appName] {
			t.usage[appName] = seconds
		}
	}
	for app, activities := range saved.Activities {
		for activity, seconds := range activities {
			if seconds > t.activities[app][activity] {
				if t.activities[app] == nil {
					t.activities[app] = make(map[string]int)
				}
				t.activities[app][activity] = seconds
			}
		}
	}
	activities, browsers := t.siteActivities(copyActivities(t.activities))
	return UsageReport{Apps: copyUsage(t.usage), Activities: activities, WebBrowsers: browsers}
}

// GetUsageRange returns per-app totals for an inclusive range of local calendar dates.
func (t *TrackerService) GetUsageRange(startDate, endDate string) (UsageReport, error) {
	start, err := time.ParseInLocation("2006-01-02", startDate, time.Local)
	if err != nil {
		return UsageReport{}, fmt.Errorf("invalid start date: %w", err)
	}
	end, err := time.ParseInLocation("2006-01-02", endDate, time.Local)
	if err != nil {
		return UsageReport{}, fmt.Errorf("invalid end date: %w", err)
	}
	if end.Before(start) {
		return UsageReport{}, fmt.Errorf("end date precedes start date")
	}
	if end.Sub(start) > 10*366*24*time.Hour {
		return UsageReport{}, fmt.Errorf("date range is limited to ten years")
	}
	// Persist live totals so a query that includes today sees the latest activity.
	today := dateKey(time.Now())
	if today >= startDate && today <= endDate {
		t.rolloverIfNeeded(today)
		if err := t.persistDailyUsage(); err != nil {
			log.Printf("save usage before range query: %v", err)
		}
	}
	report := UsageReport{Apps: make(map[string]int), Activities: make(map[string]map[string]int)}
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		stats, err := readDailyStats(dateKey(day))
		if err != nil {
			return UsageReport{}, fmt.Errorf("load usage for %s: %w", dateKey(day), err)
		}
		for app, seconds := range stats.Apps {
			report.Apps[app] += seconds
		}
		for app, activities := range stats.Activities {
			for activity, seconds := range activities {
				addSeconds(report.Activities, app, activity, seconds)
			}
		}
	}
	t.mu.Lock()
	report.Activities, report.WebBrowsers = t.siteActivities(report.Activities)
	t.mu.Unlock()
	return report, nil
}
