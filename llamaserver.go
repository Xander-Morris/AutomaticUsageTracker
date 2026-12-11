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
Reading or scrolling through a discussion is Browsing or Reading, not posting or discussing.
Use an empty place for email, chats and anything private: people's names, message or email contents or subjects, account or order numbers, personal document names.
Reuse one of the existing places, spelled exactly the same, whenever it is the same place.
Examples: {"action":"Browsing","place":"Reddit r/redscarepod"}, {"action":"Watching","place":"YouTube"}, {"action":"Coding","place":"AutomaticUsageTracker"}, {"action":"Email","place":""}, {"action":"Messaging","place":""}.
Return exactly one entry per title, in the same order as the titles.`

// labelSchema makes the model answer with an action from activityActions and a place.
var labelSchema = func() json.RawMessage {
	schema, err := json.Marshal(map[string]any{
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
	if err != nil {
		panic(err)
	}
	return schema
}()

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
func (s *llamaServer) labelTitles(ctx context.Context, app string, titles, knownPlaces []string) ([]activityGuess, error) {
	labels, err := s.requestLabels(ctx, app, titles, knownPlaces)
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
		single, err := s.requestLabels(ctx, app, []string{title}, knownPlaces)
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

func (s *llamaServer) requestLabels(ctx context.Context, app string, titles, knownPlaces []string) ([]activityGuess, error) {
	prompt, err := json.Marshal(map[string]any{"app": app, "existingPlaces": knownPlaces, "titles": titles})
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": labelSystemPrompt},
			{"role": "user", "content": string(prompt)},
		},
		"response_format": map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "activity_labels", "schema": labelSchema},
		},
		// Qwen3's step-by-step "thinking" adds nothing to short labels and costs time.
		"chat_template_kwargs": map[string]any{"enable_thinking": false},
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := s.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("ask model: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return nil, fmt.Errorf("model server returned %s: %s", response.Status, strings.TrimSpace(string(detail)))
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(response.Body).Decode(&reply); err != nil {
		return nil, fmt.Errorf("read model reply: %w", err)
	}
	if len(reply.Choices) == 0 {
		return nil, errors.New("model returned no answer")
	}
	content := strings.TrimSpace(thinkBlock.ReplaceAllString(reply.Choices[0].Message.Content, ""))
	var result struct {
		Activities []activityGuess `json:"activities"`
	}
	if err := json.Unmarshal([]byte(content), &result); err != nil {
		return nil, fmt.Errorf("parse model output: %w", err)
	}
	return result.Activities, nil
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
