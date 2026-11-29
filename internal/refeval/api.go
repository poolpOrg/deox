package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The Messages API, as much of it as the runner uses, over net/http so
// that the module keeps no dependencies.

const apiVersion = "2023-06-01"

// Client talks to the Messages API at Base with Key.
type Client struct {
	Base  string // https://api.anthropic.com, or a test's server
	Key   string
	Model string
	HTTP  *http.Client
	// Wait is how long to wait before retrying after a status of 429
	// or 5xx, given the attempt from 0 and the Retry-After header;
	// nil waits what the header says, else 2^attempt seconds.
	Wait func(attempt int, retryAfter string) time.Duration
}

// Block is one block of a message's content.
type Block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

// Message is a turn of the conversation.
type Message struct {
	Role    string  `json:"role"`
	Content []Block `json:"content"`
}

// Tool is a tool the model may call.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Request is the body of a call to /v1/messages.
type Request struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []Message `json:"messages"`
	Tools     []Tool    `json:"tools,omitempty"`
}

// Usage is what a call cost.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// Response is the answer to a call to /v1/messages.
type Response struct {
	Content    []Block `json:"content"`
	StopReason string  `json:"stop_reason"`
	Usage      Usage   `json:"usage"`
}

// Messages sends one request.
func (c *Client) Messages(req Request) (*Response, error) {
	req.Model = c.Model
	var resp Response
	if err := c.post("/v1/messages", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// CountTokens is the number of input tokens of a system prompt and one
// user message, by the API's own counter.
func (c *Client) CountTokens(system, user string) (int, error) {
	req := struct {
		Model    string    `json:"model"`
		System   string    `json:"system,omitempty"`
		Messages []Message `json:"messages"`
	}{c.Model, system, []Message{{Role: "user", Content: []Block{{Type: "text", Text: user}}}}}
	var resp struct {
		InputTokens int `json:"input_tokens"`
	}
	if err := c.post("/v1/messages/count_tokens", req, &resp); err != nil {
		return 0, err
	}
	return resp.InputTokens, nil
}

func (c *Client) post(path string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Minute}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequest("POST", strings.TrimSuffix(c.Base, "/")+path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("x-api-key", c.Key)
		req.Header.Set("anthropic-version", apiVersion)
		resp, err := hc.Do(req)
		if err != nil {
			return err
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusOK {
			return json.Unmarshal(got, out)
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < 5 {
			time.Sleep(c.wait(attempt, resp.Header.Get("retry-after")))
			continue
		}
		return fmt.Errorf("%s: %s: %s", path, resp.Status, strings.TrimSpace(string(got)))
	}
}

func (c *Client) wait(attempt int, retryAfter string) time.Duration {
	if c.Wait != nil {
		return c.Wait(attempt, retryAfter)
	}
	if s, err := strconv.Atoi(retryAfter); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	return time.Duration(1<<attempt) * time.Second
}
