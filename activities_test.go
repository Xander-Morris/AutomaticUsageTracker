package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func useTempConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
}

// fakeModelServer answers like llama-server's chat endpoint, with answer's
// guess for each title. It says the apps in browsers are web browsers named
// "Google Chrome", and no other app is.
func fakeModelServer(t *testing.T, answer func(title string) activityGuess, browsers ...string) *llamaServer {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var request struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
			ResponseFormat struct {
				Type       string `json:"type"`
				JSONSchema struct {
					Name   string          `json:"name"`
					Schema json.RawMessage `json:"schema"`
				} `json:"json_schema"`
			} `json:"response_format"`
			Kwargs map[string]bool `json:"chat_template_kwargs"`
		}
		json.NewDecoder(r.Body).Decode(&request)
		if request.ResponseFormat.Type != "json_schema" || request.Kwargs["enable_thinking"] {
			t.Errorf("unexpected request options: %+v", request)
		}
		reply := func(content []byte) {
			json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{"content": "<think>\n</think>\n" + string(content)}}},
			})
		}
		if request.ResponseFormat.JSONSchema.Name == "app_kind" {
			var prompt struct {
				App string `json:"app"`
			}
			json.Unmarshal([]byte(request.Messages[1].Content), &prompt)
			kind := appKind{Name: prompt.App}
			if containsString(browsers, prompt.App) {
				kind = appKind{Browser: true, Name: "Google Chrome"}
			}
			content, _ := json.Marshal(kind)
			reply(content)
			return
		}
		if !strings.Contains(string(request.ResponseFormat.JSONSchema.Schema), `"enum"`) {
			t.Errorf("schema has no action list: %s", request.ResponseFormat.JSONSchema.Schema)
		}
		var prompt map[string]json.RawMessage
		json.Unmarshal([]byte(request.Messages[1].Content), &prompt)
		if _, ok := prompt["existingPlaces"]; !ok {
			t.Errorf("prompt has no existingPlaces: %s", request.Messages[1].Content)
		}
		if _, ok := prompt["existingLabels"]; ok {
			t.Errorf("prompt still sends existingLabels: %s", request.Messages[1].Content)
		}
		var titles []string
		json.Unmarshal(prompt["titles"], &titles)
		guesses := make([]activityGuess, len(titles))
		for i, title := range titles {
			guesses[i] = answer(title)
		}
		content, _ := json.Marshal(map[string]any{"activities": guesses})
		reply(content)
	}))
	t.Cleanup(server.Close)
	exited := make(chan struct{})
	close(exited)
	return &llamaServer{baseURL: server.URL, cmd: &exec.Cmd{}, exited: exited, output: &tailBuffer{limit: 10}, http: server.Client()}
}

func stubModel(t *testing.T, labeler activityLabeler) *int {
	t.Helper()
	starts := 0
	previousInstall, previousStart := installLocalModel, startLabeler
	installLocalModel = func(context.Context, func(int64, int64)) (localModelPaths, error) {
		return localModelPaths{server: "llama-server", model: "model.gguf"}, nil
	}
	startLabeler = func(context.Context, localModelPaths) (activityLabeler, error) {
		starts++
		return labeler, nil
	}
	t.Cleanup(func() { installLocalModel, startLabeler = previousInstall, previousStart })
	return &starts
}

func TestLabelPendingSavesLabelsNotTitles(t *testing.T) {
	useTempConfig(t)
	starts := stubModel(t, fakeModelServer(t, func(string) activityGuess { return activityGuess{"Coding", "Tracker"} }))

	tracker := NewTrackerService()
	tracker.activityEnabled = true
	tracker.usageDate = "2026-12-10"
	secretTitle := "secret-plan.docx - Visual Studio Code"
	for range 5 {
		tracker.usage["Code.exe"]++
		tracker.recordTitle("Code.exe", secretTitle)
	}

	tracker.labelPending(context.Background())

	if status := tracker.GetActivityStatus(); status.State != "ready" {
		t.Fatalf("status = %+v", status)
	}
	if got := tracker.activities["Code.exe"]["Coding: Tracker"]; got != 5 {
		t.Fatalf("labelled seconds = %d, want 5", got)
	}
	if len(tracker.pending) != 0 {
		t.Fatalf("pending = %v", tracker.pending)
	}
	if got := tracker.recordTitle("Code.exe", secretTitle); got != "Coding: Tracker" {
		t.Fatalf("recordTitle = %q", got)
	}
	// With nothing left to label, the model is not started again.
	tracker.labelPending(context.Background())
	if *starts != 1 {
		t.Fatalf("model started %d times, want 1", *starts)
	}

	if err := tracker.persistDailyUsage(); err != nil {
		t.Fatal(err)
	}
	dir, _ := dailyUsageDirectory()
	saved, err := os.ReadFile(filepath.Join(dir, "2026-12-10.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "secret-plan") {
		t.Fatalf("raw window title was written to disk: %s", saved)
	}
	if !strings.Contains(string(saved), "Coding: Tracker") {
		t.Fatalf("label missing from saved file: %s", saved)
	}
}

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

func TestActivityDetailsOffKeepsNoTitles(t *testing.T) {
	useTempConfig(t)
	tracker := NewTrackerService()
	tracker.activityEnabled = true
	tracker.usageDate = "2026-12-10"
	tracker.recordTitle("chrome.exe", "Inbox (3) - private subject")

	if err := tracker.SetActivityDetails(false); err != nil {
		t.Fatal(err)
	}
	if len(tracker.pending) != 0 || tracker.activities["chrome.exe"][unlabeledActivity] != 1 {
		t.Fatalf("pending = %v, activities = %v", tracker.pending, tracker.activities)
	}
	if got := tracker.recordTitle("chrome.exe", "Another private subject"); got != "" || len(tracker.pending) != 0 {
		t.Fatalf("title recorded while off")
	}
	if loadActivityDetailsSetting() {
		t.Fatal("preference was not saved")
	}
	// Changing the other preference keeps this one.
	if err := writeLaunchAtLogin(true); err != nil {
		t.Fatal(err)
	}
	if loadActivityDetailsSetting() {
		t.Fatal("launch-at-login overwrote the activity preference")
	}
	if enabled, configured, _ := readLaunchAtLogin(); !enabled || !configured {
		t.Fatal("launch-at-login not saved")
	}
}

func TestDownloadVerifiedResumesAndChecksHash(t *testing.T) {
	content := bytes.Repeat([]byte("qwen3-model-bytes-"), 50000)
	sum := sha256.Sum256(content)
	sawRange := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			sawRange = true
		}
		http.ServeContent(w, r, "model.gguf", time.Time{}, bytes.NewReader(content))
	}))
	defer server.Close()

	dest := filepath.Join(t.TempDir(), "models", "model.gguf")
	os.MkdirAll(filepath.Dir(dest), 0700)
	os.WriteFile(dest+".part", content[:12345], 0600) // an interrupted earlier download
	d := pinnedDownload{name: "model.gguf", url: server.URL, sha256: hex.EncodeToString(sum[:]), size: int64(len(content))}
	last := int64(0)
	if err := downloadVerified(context.Background(), d, dest, func(n int64) { last = n }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, content) || !sawRange || last != d.size {
		t.Fatalf("resume failed: equal=%v range=%v progress=%d", bytes.Equal(got, content), sawRange, last)
	}

	bad := d
	bad.sha256 = strings.Repeat("0", 64)
	badDest := filepath.Join(t.TempDir(), "bad.gguf")
	if err := downloadVerified(context.Background(), bad, badDest, func(int64) {}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want checksum mismatch", err)
	}
	if _, err := os.Stat(badDest); !os.IsNotExist(err) {
		t.Fatal("a file that failed its checksum was installed")
	}
}

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, body := range files {
		w, _ := writer.Create(name)
		w.Write([]byte(body))
	}
	writer.Close()
	os.WriteFile(path, buffer.Bytes(), 0600)
}

func TestExtractArchive(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "runtime.zip")
	writeZip(t, archive, map[string]string{"build/bin/" + serverBinaryName(): "server", "build/bin/ggml.dll": "lib"})
	dest := filepath.Join(dir, "runtime", "b1")
	if err := extractArchive(archive, dest); err != nil {
		t.Fatal(err)
	}
	server, err := findServerBinary(dest)
	if err != nil || filepath.Base(server) != serverBinaryName() {
		t.Fatalf("server = %q, err = %v", server, err)
	}

	evil := filepath.Join(dir, "evil.zip")
	writeZip(t, evil, map[string]string{"../outside.txt": "x"})
	if err := extractArchive(evil, filepath.Join(dir, "runtime", "b2")); err == nil {
		t.Fatal("archive entry outside the install folder was accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "runtime", "outside.txt")); !os.IsNotExist(err) {
		t.Fatal("file written outside the install folder")
	}
}
