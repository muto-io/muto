package nats_test

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/muto-io/muto/core/messaging"
	"github.com/muto-io/muto/core/messaging/nats"
	natsgo "github.com/nats-io/nats.go"
)

// plainServer greets like a NATS server that has no TLS.
func plainServer(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(conn, "INFO {\"server_id\":\"t\",\"max_payload\":1048576}\r\n")
			go func() { _, _ = io.Copy(io.Discard, conn); _ = conn.Close() }()
		}
	}()
	return l.Addr().String()
}

func TestNATSRefusesPasswordWithoutTLS(t *testing.T) {
	_, err := nats.New(&messaging.Config{URLs: []string{"nats://127.0.0.1:1"}, Username: "u", Password: "p"})
	if err == nil || !strings.Contains(err.Error(), "AllowInsecureAuth") {
		t.Errorf("err = %v", err)
	}
}

func TestNATSDoesNotFallBackToPlainText(t *testing.T) {
	_, err := nats.New(&messaging.Config{
		URLs: []string{"nats://" + plainServer(t)}, Username: "u", Password: "p",
		TLS: &tls.Config{MinVersion: tls.VersionTLS12},
	})
	if !errors.Is(err, natsgo.ErrSecureConnWanted) {
		t.Errorf("err = %v, want %v", err, natsgo.ErrSecureConnWanted)
	}
}
