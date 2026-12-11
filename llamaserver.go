package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const labelSystemPrompt = `You label desktop activity for a private time tracker that runs entirely on the user's computer.
For each window title, give the action (one word from the allowed list) and the place.
The place is the website, project, game or community. For Reddit it is "Reddit r/<subreddit>". For other websites it is the site name. The place is never the title or topic of a post, thread, video, page or search.
When "webBrowser" is true the titles are browser tabs, and the place is always the website's name, also for email and chat sites (for example "Gmail" or "Proton Mail"). It is never the browser's own name, such as "Google Chrome".
Reading or scrolling through a discussion is Browsing or Reading, not posting or discussing.
Outside web browsers, use an empty place for email, chats and anything private. Never put private details in a place: people's names, message or email contents or subjects, account or order numbers, personal document names.
Reuse one of the existing places, spelled exactly the same, whenever it is the same place.
Examples: {"action":"Browsing","place":"Reddit r/redscarepod"}, {"action":"Watching","place":"YouTube"}, {"action":"Coding","place":"AutomaticUsageTracker"}, {"action":"Email","place":""}, {"action":"Messaging","place":""}.
Return exactly one entry per title, in the same order as the titles.`

// labelSchema makes the model answer with an action from activityActions and a place.
var labelSchema = mustMarshal(map[string]any{
	"type": "object",
	"properties": map[string]any{
		"activities": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{"type": "string", "enum": activityActions},
					"place":  map[string]any{"type": "string"},
				},
				"required": []string{"action", "place"},
			},
		},
	},
	"required": []string{"activities"},
})

const kindSystemPrompt = `You classify desktop apps for a private time tracker that runs entirely on the user's computer.
Given an app's file name and some of its window titles, say whether it is a web browser: an app for visiting any website, such as Chrome, Edge, Firefox, Safari, Brave or Opera.
An app made for one service or task is not a web browser, even if it is built on web technology: Discord, Slack, Spotify, Visual Studio Code, Notion and File Explorer are not web browsers.
Also give the app's product name as its window titles spell it, such as "Google Chrome" or "Visual Studio Code", or its usual name if the titles do not show it.`

var kindSchema = mustMarshal(map[string]any{
	"type": "object",
	"properties": map[string]any{
		"browser": map[string]any{"type": "boolean"},
		"name":    map[string]any{"type": "string"},
	},
	"required": []string{"browser", "name"},
})

func mustMarshal(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}

const serverStartTimeout = 2 * time.Minute

// llamaServer is a llama.cpp server process the app runs only while it labels
// a batch. It listens on the loopback address alone, so nothing leaves the machine.
type llamaServer struct {
	baseURL string
	cmd     *exec.Cmd
	exited  chan struct{}
	output  *tailBuffer
	http    *http.Client
}

// startLlamaServer starts the server and waits until the model has loaded.
func startLlamaServer(ctx context.Context, paths localModelPaths) (*llamaServer, error) {
	port, err := freeLoopbackPort()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(paths.server,
		"--model", paths.model,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--ctx-size", "8192",
		"--parallel", "1",
		"--n-gpu-layers", "99",
		"--jinja",
	)
	cmd.Dir = filepath.Dir(paths.server)
	// Server output is kept in memory only, to explain a failed start.
	output := &tailBuffer{limit: 4096}
	cmd.Stdout = output
	cmd.Stderr = output
	configureServerProcess(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start model server: %w", err)
	}
	attachServerProcess(cmd)
	server := &llamaServer{
		baseURL: "http://127.0.0.1:" + strconv.Itoa(port),
		cmd:     cmd,
		exited:  make(chan struct{}),
		output:  output,
		http:    &http.Client{},
	}
	go func() {
		_ = cmd.Wait()
		close(server.exited)
	}()
	if err := server.waitUntilReady(ctx); err != nil {
		server.stop()
		return nil, err
	}
	return server, nil
}

func (s *llamaServer) waitUntilReady(ctx context.Context) error {
	deadline := time.NewTimer(serverStartTimeout)
	defer deadline.Stop()
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("model server took too long to start")
		case <-s.exited:
			return fmt.Errorf("model server stopped while starting: %s", s.output.String())
		case <-poll.C:
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/health", nil)
			if err != nil {
				return err
			}
			response, err := s.http.Do(request)
			if err != nil {
				continue
			}
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
	}
}

func (s *llamaServer) stop() {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	select {
	case <-s.exited:
	case <-time.After(10 * time.Second):
	}
}

// labelTitles asks the model for one action and place per window title.
func (s *llamaServer) labelTitles(ctx context.Context, app string, browser bool, titles, knownPlaces []string) ([]activityGuess, error) {
	labels, err := s.requestLabels(ctx, app, browser, titles, knownPlaces)
	if err == nil && len(labels) == len(titles) {
		return labels, nil
	}
	if len(titles) == 1 || ctx.Err() != nil {
		if err == nil {
			err = fmt.Errorf("model returned %d labels for 1 title", len(labels))
		}
		return nil, err
	}
	// A batch that came back malformed is retried one title at a time.
	labels = make([]activityGuess, 0, len(titles))
	for _, title := range titles {
		single, err := s.requestLabels(ctx, app, browser, []string{title}, knownPlaces)
		if err != nil {
			return nil, err
		}
		if len(single) != 1 {
			return nil, fmt.Errorf("model returned %d labels for 1 title", len(single))
		}
		labels = append(labels, single[0])
	}
	return labels, nil
}

var thinkBlock = regexp.MustCompile(`(?s)<think>.*?</think>`)

func (s *llamaServer) requestLabels(ctx context.Context, app string, browser bool, titles, knownPlaces []string) ([]activityGuess, error) {
	var result struct {
		Activities []activityGuess `json:"activities"`
	}
	prompt := map[string]any{"app": app, "webBrowser": browser, "existingPlaces": knownPlaces, "titles": titles}
	if err := s.ask(ctx, labelSystemPrompt, prompt, "activity_labels", labelSchema, &result); err != nil {
		return nil, err
	}
	return result.Activities, nil
}

// classifyApp asks whether an app is a web browser, and for its name.
func (s *llamaServer) classifyApp(ctx context.Context, app string, titles []string) (appKind, error) {
	var kind appKind
	prompt := map[string]any{"app": app, "titles": titles}
	err := s.ask(ctx, kindSystemPrompt, prompt, "app_kind", kindSchema, &kind)
	return kind, err
}

// ask sends one chat request whose answer must match schema, and decodes the
// answer into result.
func (s *llamaServer) ask(ctx context.Context, system string, prompt any, schemaName string, schema json.RawMessage, result any) error {
	user, err := json.Marshal(prompt)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": string(user)},
		},
		"response_format": map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": schemaName, "schema": schema},
		},
		// Qwen3's step-by-step "thinking" adds nothing to short labels and costs time.
		"chat_template_kwargs": map[string]any{"enable_thinking": false},
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := s.http.Do(request)
	if err != nil {
		return fmt.Errorf("ask model: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("model server returned %s: %s", response.Status, strings.TrimSpace(string(detail)))
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(response.Body).Decode(&reply); err != nil {
		return fmt.Errorf("read model reply: %w", err)
	}
	if len(reply.Choices) == 0 {
		return errors.New("model returned no answer")
	}
	content := strings.TrimSpace(thinkBlock.ReplaceAllString(reply.Choices[0].Message.Content, ""))
	if err := json.Unmarshal([]byte(content), result); err != nil {
		return fmt.Errorf("parse model output: %w", err)
	}
	return nil
}

func freeLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	data  []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if len(b.data) > b.limit {
		b.data = b.data[len(b.data)-b.limit:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}
