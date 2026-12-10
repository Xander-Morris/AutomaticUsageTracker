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
}

type DailyStats struct {
	Date string         `json:"date"`
	Apps map[string]int `json:"apps"`
}

type TrackerService struct {
	app          *application.App
	cancel       context.CancelFunc
	loopDone     chan struct{}
	mu           sync.Mutex
	usage        map[string]int
	usageDate    string
	startAtLogin bool
}

func NewTrackerService() *TrackerService {
	return &TrackerService{
		usage: make(map[string]int),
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

			activeApp := getActiveWindowProcess()
			if activeApp == "" {
				continue
			}
			appName := filepath.Base(activeApp)
			today := dateKey(time.Now())
			t.rolloverIfNeeded(today)

			t.mu.Lock()
			t.usage[appName]++
			currentTotal := t.usage[appName]
			usageDate := t.usageDate
			t.mu.Unlock()

			// Push live update to the frontend via Wails Events
			t.app.Event.Emit("usage:update", AppStat{
				Date:    usageDate,
				AppName: appName,
				Seconds: currentTotal,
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
	newUsage, err := readDailyUsage(today)
	if err != nil {
		log.Printf("load daily usage for %s: %v", today, err)
	}
	t.usageDate = today
	t.usage = newUsage
	t.mu.Unlock()

	if previousDate != "" {
		if err := writeDailyUsage(previousDate, previousUsage); err != nil {
			log.Printf("save daily usage for %s: %v", previousDate, err)
		}
	}
}

func (t *TrackerService) persistDailyUsage() error {
	t.mu.Lock()
	date := t.usageDate
	usage := copyUsage(t.usage)
	t.mu.Unlock()
	if date == "" {
		return nil
	}
	return writeDailyUsage(date, usage)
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
	dir, err := dailyUsageDirectory()
	if err != nil {
		return map[string]int{}, err
	}
	data, err := os.ReadFile(filepath.Join(dir, date+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]int{}, nil
	}
	if err != nil {
		return map[string]int{}, err
	}
	var stats DailyStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return map[string]int{}, err
	}
	if stats.Date != date || stats.Apps == nil {
		return map[string]int{}, nil
	}
	return stats.Apps, nil
}

func writeDailyUsage(date string, usage map[string]int) error {
	dir, err := dailyUsageDirectory()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(DailyStats{Date: date, Apps: usage}, "", "  ")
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

// GetStats is bound to the frontend so the UI can fetch data on load
func (t *TrackerService) GetStats() DailyStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	return DailyStats{Date: t.usageDate, Apps: copyUsage(t.usage)}
}
