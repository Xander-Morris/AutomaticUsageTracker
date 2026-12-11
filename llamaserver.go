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
	"unicode/utf8"
)

const labelSystemPrompt = `You label desktop activity for a private time tracker that runs entirely on the user's computer.
For each window title, write a short label (2 to 6 words) saying what the user was doing in that app.
Good labels: "Coding: AutomaticUsageTracker", "Watching YouTube", "Reading docs: Go", "Messaging", "Email", "Browsing: Reddit", "Editing spreadsheet".
Name a project, website, game or topic when it makes the label more useful.
Never include people's names, message or email contents or subjects, account or order numbers, the names of personal documents, or anything else private: use a general label such as "Messaging" or "Email" instead.
Reuse one of the existing labels whenever it fits, spelled exactly the same.
Return exactly one label per title, in the same order as the titles.`

var labelSchema = json.RawMessage(`{"type":"object","properties":{"activities":{"type":"array","items":{"type":"string"}}},"required":["activities"]}`)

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

// labelTitles asks the model for one activity label per window title.
func (s *llamaServer) labelTitles(ctx context.Context, app string, titles, known []string) ([]string, error) {
	labels, err := s.requestLabels(ctx, app, titles, known)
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
	labels = make([]string, 0, len(titles))
	for _, title := range titles {
		single, err := s.requestLabels(ctx, app, []string{title}, known)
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

func (s *llamaServer) requestLabels(ctx context.Context, app string, titles, known []string) ([]string, error) {
	prompt, err := json.Marshal(map[string]any{"app": app, "existingLabels": known, "titles": titles})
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
		Activities []string `json:"activities"`
	}
	if err := json.Unmarshal([]byte(content), &result); err != nil {
		return nil, fmt.Errorf("parse model output: %w", err)
	}
	for i, label := range result.Activities {
		result.Activities[i] = cleanLabel(label)
	}
	return result.Activities, nil
}

func cleanLabel(label string) string {
	label = strings.Join(strings.Fields(label), " ")
	label = strings.Trim(label, `"'.`)
	if utf8.RuneCountInString(label) > 48 {
		label = strings.TrimSpace(string([]rune(label)[:48]))
	}
	if label == "" {
		return "Other"
	}
	return label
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
