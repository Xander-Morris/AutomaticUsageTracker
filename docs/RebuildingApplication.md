# Rebuilding the application (Windows)

Run every command in PowerShell from the project root (the folder that contains `main.go`).

## One-time setup

1. Install [Go](https://go.dev/dl/) (the version in `go.mod` or newer) and [Node.js](https://nodejs.org/) (22 or newer).
2. Install the Wails command line tool:

   ```powershell
   go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0
   ```

3. Check that all three are found. If `wails3` is not, add `%USERPROFILE%\go\bin` to your `PATH` and open a new terminal.

   ```powershell
   go version
   node --version
   wails3 version
   ```

## Rebuild

1. **Quit the running app.** Right-click its tray icon and choose **Quit and stop tracking**. Closing the window is not enough, because the app keeps running in the tray.

2. **Build.**

   ```powershell
   wails3 task build
   ```

   This installs frontend packages if needed, generates the bindings, builds the frontend and compiles the Go code. You do not need to run `npm` yourself.

3. **Restore the file that the build deletes.** The last build step removes every `.syso` file, including `wails_windows_amd64.syso`, which is tracked in Git.

   ```powershell
   git checkout -- wails_windows_amd64.syso
   ```

4. **Start the new build.**

   ```powershell
   Start-Process .\bin\automaticusagetracker.exe
   ```

5. **Check it worked.** The window should open and show your changes. This command shows when the executable was last built:

   ```powershell
   (Get-Item .\bin\automaticusagetracker.exe).LastWriteTime
   ```

## Version numbers and automatic updates

A build made with the command above has version `0.0.0`. The app checks GitHub for a newer release 8 seconds after it starts, then every hour. **Once a release exists, it will download that release and replace your local build.**

To prevent this, give your build a version higher than the latest release:

```powershell
wails3 task build APP_VERSION=999.0.0
```

A build with this version will not update itself until a release has a higher number.

## While you are making changes

To see changes without rebuilding each time, quit the tray app and run:

```powershell
wails3 task dev
```

Press `Ctrl+C` to stop it.

## Troubleshooting

| Problem | Fix |
| --- | --- |
| Your changes do not appear | The old copy is still running. Quit it from the tray, then start the new executable. Only one copy can run at a time, so opening a second one just shows the first. |
| `wails3` is not recognized | Add `%USERPROFILE%\go\bin` to your `PATH` and open a new terminal. |
| The build says it cannot write the `.exe` | Quit the app from the tray, or end `automaticusagetracker.exe` in Task Manager, then build again. |
| Frontend errors about missing packages | Run `npm install` inside the `frontend` folder, then build again. |
| A file named `automaticusagetracker.exe~` appears in `bin` | It is the old executable, kept because the app was running during the build. Quit the app and delete it. |
