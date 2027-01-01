package kafka_test

import (
	"crypto/tls"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/muto-io/muto/core/messaging"
	"github.com/muto-io/muto/core/messaging/kafka"
)

func TestKafkaRefusesPasswordWithoutTLS(t *testing.T) {
	_, err := kafka.New(&messaging.Config{URLs: []string{"127.0.0.1:1"}, Username: "u", Password: "p"})
	if err == nil || !strings.Contains(err.Error(), "AllowInsecureAuth") {
		t.Errorf("err = %v", err)
	}
}

func TestKafkaUsesTLS(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	first := make(chan byte, 1)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			b := make([]byte, 1)
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.ReadFull(conn, b); err == nil {
				select {
				case first <- b[0]:
				default:
				}
			}
			_ = conn.Close()
		}
	}()

	go func() {
		bus, err := kafka.New(&messaging.Config{URLs: []string{l.Addr().String()}, TLS: &tls.Config{MinVersion: tls.VersionTLS12}})
		if err == nil {
			_ = bus.Close()
		}
	}()

	select {
	case b := <-first:
		if b != 0x16 { // TLS handshake record
			t.Errorf("first byte = %#x, want a TLS handshake", b)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no connection")
	}
}
