// SPDX-License-Identifier: Apache-2.0

// Package clusterlogs saves the logs of a test cluster container.
package clusterlogs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const containerdLog = "/var/lib/rancher/k3s/agent/containerd/containerd.log"

// Container is the part of a testcontainers container that Save reads.
type Container interface {
	Logs(ctx context.Context) (io.ReadCloser, error)
	CopyFileFromContainer(ctx context.Context, path string) (io.ReadCloser, error)
}

// Save writes k3s.log (with the kubelet) and containerd.log to dir, as far as it can.
func Save(ctx context.Context, c Container, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	logs, logsErr := c.Logs(ctx)
	containerd, containerdErr := c.CopyFileFromContainer(ctx, containerdLog)
	return errors.Join(
		write(filepath.Join(dir, "k3s.log"), logs, logsErr),
		write(filepath.Join(dir, "containerd.log"), containerd, containerdErr),
	)
}

func write(path string, src io.ReadCloser, err error) (result error) {
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	defer func() { result = errors.Join(result, src.Close()) }()

	dst, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, dst.Close()) }()

	_, err = io.Copy(dst, src)
	return err
}
