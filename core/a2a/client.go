// SPDX-License-Identifier: Apache-2.0
package a2a

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const maxResponseBytes = 10 << 20

// A2AClient sends tasks to agents via an A2A gateway.
type A2AClient struct {
	gatewayURL string
	authToken  string
	httpClient *http.Client
}

// TaskResult is the response from a SendTask or GetTaskStatus call.
type TaskResult struct {
	TaskID string
	State  string // submitted | working | completed | failed
	Output []byte
}

// New creates an A2AClient. Returns an error if GatewayURL is empty.
func New(cfg *Config) (*A2AClient, error) {
	if cfg.GatewayURL == "" {
		return nil, fmt.Errorf("a2a: GatewayURL must not be empty")
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	return &A2AClient{
		gatewayURL: cfg.GatewayURL,
		authToken:  cfg.AuthToken,
		httpClient: &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport), Timeout: timeout},
	}, nil
}

// SendTask submits a task payload to the named agent via the A2A gateway.
// The caller is responsible for retry logic.
func (c *A2AClient) SendTask(ctx context.Context, agentID string, payload []byte) (*TaskResult, error) {
	body := map[string]any{"agentId": agentID, "payload": payload}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("a2a: marshal send task: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.gatewayURL+"/tasks/send", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("a2a: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.authToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.authToken)
	}
	return c.doRequest(req)
}

// GetTaskStatus polls the current state of a task from the gateway.
func (c *A2AClient) GetTaskStatus(ctx context.Context, taskID string) (*TaskResult, error) {
	// Escaping leaves dots alone, and "." or ".." would change the path.
	if taskID == "" || taskID == "." || taskID == ".." {
		return nil, fmt.Errorf("a2a: invalid task ID %q", taskID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/tasks/%s/status", c.gatewayURL, url.PathEscape(taskID)), nil)
	if err != nil {
		return nil, fmt.Errorf("a2a: create request: %w", err)
	}
	if c.authToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.authToken)
	}
	return c.doRequest(req)
}

type gatewayResponse struct {
	TaskID string          `json:"taskId"`
	State  string          `json:"state"`
	Output json.RawMessage `json:"output"`
}

func (c *A2AClient) doRequest(req *http.Request) (*TaskResult, error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("a2a: http: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("a2a: gateway returned %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("a2a: read response: %w", err)
	}
	if len(raw) > maxResponseBytes {
		return nil, fmt.Errorf("a2a: response is larger than %d bytes", maxResponseBytes)
	}
	var gr gatewayResponse
	if err := json.Unmarshal(raw, &gr); err != nil {
		return nil, fmt.Errorf("a2a: unmarshal response: %w", err)
	}
	return &TaskResult{
		TaskID: gr.TaskID,
		State:  gr.State,
		Output: []byte(gr.Output),
	}, nil
}
