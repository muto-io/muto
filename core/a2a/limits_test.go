package a2a_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/muto-io/muto/core/a2a"
)

func client(t *testing.T, timeout time.Duration, handler http.HandlerFunc) *a2a.A2AClient {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := a2a.New(&a2a.Config{GatewayURL: srv.URL, Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSlowGatewayTimesOut(t *testing.T) {
	c := client(t, 50*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	if _, err := c.GetTaskStatus(context.Background(), "t"); err == nil {
		t.Error("no timeout")
	}
}

func TestOversizedResponseIsRefused(t *testing.T) {
	c := client(t, 0, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"output":"` + strings.Repeat("a", 10<<20) + `"}`))
	})
	_, err := c.GetTaskStatus(context.Background(), "t")
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("err = %v", err)
	}
}

func TestTaskIDStaysOnePathSegment(t *testing.T) {
	var path string
	c := client(t, 0, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{}`))
	})
	if _, err := c.GetTaskStatus(context.Background(), "../x?y"); err != nil {
		t.Fatal(err)
	}
	if path != "/tasks/..%2Fx%3Fy/status" {
		t.Errorf("path = %s", path)
	}
	for _, id := range []string{"", ".", ".."} {
		if _, err := c.GetTaskStatus(context.Background(), id); err == nil {
			t.Errorf("task ID %q accepted", id)
		}
	}
}
