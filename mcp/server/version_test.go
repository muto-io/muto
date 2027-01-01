package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestServerReportsItsVersion(t *testing.T) {
	s := New(nil, "v9.9.9")
	resp := s.srv.HandleMessage(context.Background(), json.RawMessage(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
	out, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"version":"v9.9.9"`) {
		t.Errorf("server info lacks the version: %s", out)
	}
}
