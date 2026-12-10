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
	Date        string `json:"date"`
	AppName     string `json:"appName"`
	Seconds     int    `json:"seconds"`
	WindowTitle string `json:"windowTitle"`
}

type DailyStats struct {
	Date    string                    `json:"date"`
	Apps    map[string]int            `json:"apps"`
	Windows map[string]map[string]int `json:"windows,omitempty"`
}

type UsageReport struct {
	Apps    map[string]int            `json:"apps"`
	Windows map[string]map[string]int `json:"windows"`
}

type TrackerService struct {
	app          *application.App
	cancel       context.CancelFunc
	loopDone     chan struct{}
	mu           sync.Mutex
	usage        map[string]int
	windows      map[string]map[string]int
	usageDate    string
	startAtLogin bool
}

func NewTrackerService() *TrackerService {
	return &TrackerService{
		usage:   make(map[string]int),
		windows: make(map[string]map[string]int),
	}
}

// ServiceStartup is automatically called by Wails v3 when the app starts
func (t *TrackerService) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	t.app = application.Get()
	t.initializeLaunchAtLogin()
	today := dateKey(time.Now())
	usage, err := readDailyUsage(today)
	if err != nil {
		log.Printf("load daily usage: %v", err)
	}
	t.usageDate = today
	t.usage = usage
	if saved, err := readDailyStats(today); err == nil {
		t.windows = saved.Windows
	}
	loopCtx, cancel := context.WithCancel(ctx)
	t.cancel = cancel
	t.loopDone = make(chan struct{})

	go func() {
		defer close(t.loopDone)
		t.trackLoop(loopCtx)
	}()
	return nil
}

type trackerSettings struct {
	StartAtLogin bool `json:"startAtLogin"`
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
	if t.app.Env.Info().Debug {
		return false
	}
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

func readLaunchAtLogin() (enabled, configured bool, err error) {
	path, err := launchSettingsPath()
	if err != nil {
		return false, false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	var settings trackerSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		return false, true, err
	}
	return settings.StartAtLogin, true, nil
}

func writeLaunchAtLogin(enabled bool) error {
	path, err := launchSettingsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(trackerSettings{StartAtLogin: enabled})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

// ServiceShutdown cleans up the background goroutine when the app closes
func (t *TrackerService) ServiceShutdown() error {
	if t.cancel != nil {
		t.cancel()
	}
	if t.loopDone != nil {
		<-t.loopDone
	}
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
			if windowTitle != "" {
				if t.windows[appName] == nil {
					t.windows[appName] = make(map[string]int)
				}
				t.windows[appName][windowTitle]++
			}
			currentTotal := t.usage[appName]
			usageDate := t.usageDate
			t.mu.Unlock()

			// Push live update to the frontend via Wails Events
			t.app.Event.Emit("usage:update", AppStat{
				Date:        usageDate,
				AppName:     appName,
				Seconds:     currentTotal,
				WindowTitle: windowTitle,
			})
		}
	}
}

func (t *TrackerService) rolloverIfNeeded(today string) {
	t.mu.Lock()
	if t.usageDate == today {
		t.mu.Unlock()
		return
	}
	previousDate := t.usageDate
	previousUsage := copyUsage(t.usage)
	previousWindows := copyWindows(t.windows)
	newUsage, err := readDailyUsage(today)
	if err != nil {
		log.Printf("load daily usage for %s: %v", today, err)
	}
	t.usageDate = today
	t.usage = newUsage
	newStats, statsErr := readDailyStats(today)
	t.windows = make(map[string]map[string]int)
	if statsErr == nil && newStats.Windows != nil {
		t.windows = newStats.Windows
	}
	t.mu.Unlock()

	if previousDate != "" {
		if err := writeDailyStats(previousDate, previousUsage, previousWindows); err != nil {
			log.Printf("save daily usage for %s: %v", previousDate, err)
		}
	}
}

func (t *TrackerService) persistDailyUsage() error {
	t.mu.Lock()
	date := t.usageDate
	usage := copyUsage(t.usage)
	windowsUsage := copyWindows(t.windows)
	t.mu.Unlock()
	if date == "" {
		return nil
	}
	return writeDailyStats(date, usage, windowsUsage)
}

func copyWindows(source map[string]map[string]int) map[string]map[string]int {
	result := make(map[string]map[string]int, len(source))
	for app, titles := range source {
		result[app] = copyUsage(titles)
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

func readDailyUsage(date string) (map[string]int, error) {
	stats, err := readDailyStats(date)
	return stats.Apps, err
}

func readDailyStats(date string) (DailyStats, error) {
	dir, err := dailyUsageDirectory()
	if err != nil {
		return DailyStats{Apps: map[string]int{}}, err
	}
	data, err := os.ReadFile(filepath.Join(dir, date+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return DailyStats{Apps: map[string]int{}}, nil
	}
	if err != nil {
		return DailyStats{Apps: map[string]int{}}, err
	}
	var stats DailyStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return DailyStats{Apps: map[string]int{}}, err
	}
	if stats.Date != date || stats.Apps == nil {
		return DailyStats{Apps: map[string]int{}}, nil
	}
	if stats.Windows == nil {
		stats.Windows = make(map[string]map[string]int)
	}
	return stats, nil
}

func writeDailyUsage(date string, usage map[string]int) error {
	return writeDailyStats(date, usage, nil)
}

func writeDailyStats(date string, usage map[string]int, windowsUsage map[string]map[string]int) error {
	dir, err := dailyUsageDirectory()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(DailyStats{Date: date, Apps: usage, Windows: windowsUsage}, "", "  ")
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
	for app, titles := range saved.Windows {
		if t.windows[app] == nil {
			t.windows[app] = make(map[string]int)
		}
		for title, seconds := range titles {
			if seconds > t.windows[app][title] {
				t.windows[app][title] = seconds
			}
		}
	}
	return UsageReport{Apps: copyUsage(t.usage), Windows: copyWindows(t.windows)}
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
	report := UsageReport{Apps: make(map[string]int), Windows: make(map[string]map[string]int)}
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		stats, err := readDailyStats(dateKey(day))
		if err != nil {
			return UsageReport{}, fmt.Errorf("load usage for %s: %w", dateKey(day), err)
		}
		for app, seconds := range stats.Apps {
			report.Apps[app] += seconds
		}
		for app, titles := range stats.Windows {
			if report.Windows[app] == nil {
				report.Windows[app] = make(map[string]int)
			}
			for title, seconds := range titles {
				report.Windows[app][title] += seconds
			}
		}
	}
	return report, nil
}
