package main

import (
	"context"
	"embed"
	"log"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/icons"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

var appVersion = "0.0.0"

const githubReleaseRepository = "Xander-Morris/AutomaticUsageTracker"

// Wails uses Go's `embed` package to embed the frontend files into the binary.
// Any files in the frontend/dist folder will be embedded into the binary and
// made available to the frontend.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

//go:embed frontend/public/wails.png
var trayIcon []byte

func init() {
	// Register custom events so the Wails binding generator can expose their types.
	// This is not required, but the binding generator will pick up registered events
	// and provide a strongly typed JS/TS API for them.
	application.RegisterEvent[AppStat]("usage:update")
	application.RegisterEvent[string](ActivitiesUpdateEvent)
	application.RegisterEvent[ActivityStatus](ActivityStatusEvent)
}

// main initializes and runs the application.
func main() {
	setTaskbarIdentity()

	startInBackground := false
	for _, arg := range os.Args[1:] {
		if arg == "--background" {
			startInBackground = true
			break
		}
	}

	// Create a new Wails application by providing the necessary options.
	// Variables 'Name' and 'Description' are for application metadata.
	// 'Assets' configures the asset server with the 'FS' variable pointing to the frontend files.
	// 'Bind' is a list of Go struct instances. The frontend has access to the methods of these instances.
	// 'Mac' options tailor the application when running an macOS.
	var window *application.WebviewWindow
	app := application.New(application.Options{
		Name:        "AutomaticUsageTracker",
		Description: "Automatically tracks your app usage",
		Services: []application.Service{
			application.NewService(NewTrackerService()),
		},
		// Only one tracker may run at a time. Opening the app again shows the
		// window of the copy already in the tray, then the new process exits.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.xander-morris.automaticusagetracker",
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				if window == nil || slices.Contains(data.Args, "--background") {
					return
				}
				window.Show()
				window.UnMinimise()
				window.Focus()
			},
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyAccessory,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
		},
		Linux: application.LinuxOptions{
			DisableQuitOnLastWindowClosed: true,
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
	})
	configureAutomaticUpdates(app)
	tray := app.SystemTray.New()

	// Create a new window with the necessary options.
	// 'Title' is the title of the window.
	// 'Mac' options tailor the window when running on macOS.
	// 'BackgroundColour' is the background colour of the window.
	// 'URL' is the URL that will be loaded into the webview.
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Automatic Usage Tracker",
		// Window sized to the golden ratio (1000 / 618 ≈ 1.618).
		Width:  1000,
		Height: 618,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: windowBackground(true),
		URL:              "/",
		Hidden:           startInBackground,
		StartState: application.WindowStateFullscreen,
	})
	// The system theme is only readable once the app is running.
	matchSystemTheme := func(*application.ApplicationEvent) {
		window.SetBackgroundColour(windowBackground(app.Env.IsDarkMode()))
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, matchSystemTheme)
	app.Event.OnApplicationEvent(events.Common.ThemeChanged, matchSystemTheme)
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		window.Hide()
		event.Cancel()
	})

	menu := app.NewMenu()
	menu.Add("Open Usage Tracker").OnClick(func(_ *application.Context) {
		tray.ShowWindow()
	})
	menu.AddSeparator()
	menu.Add("Quit and stop tracking").OnClick(func(_ *application.Context) {
		app.Quit()
	})
	tray.SetIcon(trayIcon)
	tray.SetTooltip("Automatic Usage Tracker")
	tray.SetMenu(menu)
	tray.AttachWindow(window)
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(icons.SystrayMacTemplate)
	}

	// Run the application. This blocks until the application has been exited.
	err := app.Run()

	// If an error occurred while running the application, log it and exit.
	if err != nil {
		log.Fatal(err)
	}
}

// windowBackground matches the page's --ink colour so the window does not flash
// the wrong shade before the page paints. Keep in step with public/style.css.
func windowBackground(dark bool) application.RGBA {
	if dark {
		return application.NewRGB(6, 7, 15)
	}
	return application.NewRGB(244, 245, 249)
}

func configureAutomaticUpdates(app *application.App) {
	provider, err := github.New(github.Config{
		Repository:    githubReleaseRepository,
		ChecksumAsset: "SHA256SUMS",
	})
	if err != nil {
		log.Printf("configure GitHub updates: %v", err)
		return
	}
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: appVersion,
		Providers:      []updater.Provider{provider},
		Window:         updater.WindowNone,
	}); err != nil {
		log.Printf("configure GitHub updates: %v", err)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	app.OnShutdown(cancel)
	go func() {
		initialCheck := time.NewTimer(8 * time.Second)
		defer initialCheck.Stop()
		retry := time.NewTicker(time.Hour)
		defer retry.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-initialCheck.C:
				checkAndApplyUpdate(ctx, app)
			case <-retry.C:
				checkAndApplyUpdate(ctx, app)
			}
		}
	}()
}

func checkAndApplyUpdate(ctx context.Context, app *application.App) {
	release, err := app.Updater.Check(ctx)
	if err != nil {
		log.Printf("check for updates: %v", err)
		return
	}
	if release == nil {
		return
	}
	log.Printf("downloading Automatic Usage Tracker %s", release.Version)
	if err := app.Updater.DownloadAndInstall(ctx); err != nil {
		log.Printf("download update: %v", err)
		return
	}
	if err := app.Updater.Restart(ctx); err != nil {
		log.Printf("restart to apply update: %v", err)
	}
}
