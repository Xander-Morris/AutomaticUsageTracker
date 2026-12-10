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
	AppName string `json:"appName"`
	Seconds int    `json:"seconds"`
}

type TrackerService struct {
	app          *application.App
	cancel       context.CancelFunc
	mu           sync.Mutex
	usage        map[string]int // Replace with SQLite in production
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
	loopCtx, cancel := context.WithCancel(ctx)
	t.cancel = cancel

	go t.trackLoop(loopCtx)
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
	return nil
}

func (t *TrackerService) trackLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if isUserIdle(5 * time.Minute) {
				continue
			}

			activeApp := getActiveWindowProcess()
			if activeApp == "" {
				continue
			}
			appName := filepath.Base(activeApp)

			t.mu.Lock()
			t.usage[appName]++
			currentTotal := t.usage[appName]
			t.mu.Unlock()

			// Push live update to the frontend via Wails Events
			t.app.Event.Emit("usage:update", AppStat{
				AppName: appName,
				Seconds: currentTotal,
			})
		}
	}
}

// GetStats is bound to the frontend so the UI can fetch data on load
func (t *TrackerService) GetStats() map[string]int {
	t.mu.Lock()
	defer t.mu.Unlock()

	copyMap := make(map[string]int, len(t.usage))
	for k, v := range t.usage {
		copyMap[k] = v
	}
	return copyMap
}
