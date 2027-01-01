// SPDX-License-Identifier: Apache-2.0
package messaging

import (
	"context"
	"crypto/tls"
	"fmt"
	"github.com/muto-io/muto/core/agent"
)

type BusType = string

const (
	BusTypeNATS  BusType = "nats"
	BusTypeKafka BusType = "kafka"
)

type MessageBus interface {
	Publish(ctx context.Context, topic string, msg []byte) error
	Subscribe(ctx context.Context, topic string, handler agent.MsgHandler) error
	Close() error
}

type Config struct {
	URLs     []string
	Username string
	Password string
	// TLS encrypts the connection; nil leaves it unencrypted.
	TLS *tls.Config
	// AllowInsecureAuth permits sending Username and Password without TLS.
	AllowInsecureAuth bool
}

// CheckAuth returns an error if a password would travel unencrypted without
// AllowInsecureAuth.
func (c *Config) CheckAuth(encrypted bool) error {
	if c.Username != "" && !encrypted && !c.AllowInsecureAuth {
		return fmt.Errorf("refusing to send credentials without TLS: set TLS, or AllowInsecureAuth")
	}
	return nil
}
