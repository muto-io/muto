// SPDX-License-Identifier: Apache-2.0

// Package clusterlogs saves the logs and state of a test cluster.
package clusterlogs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	tcexec "github.com/testcontainers/testcontainers-go/exec"
)

const containerdLog = "/var/lib/rancher/k3s/agent/containerd/containerd.log"

// dumpStacks prints a goroutine dump of containerd.
const dumpStacks = `pid=$(pidof containerd) && kill -USR1 "$pid" || exit 1
dump=/tmp/containerd.$pid.stacks.log
for _ in $(seq 50); do
	grep -q "stack dump written to $dump" ` + containerdLog + ` && exec cat "$dump"
	sleep 0.1
done
echo "no stack dump after 5s" >&2
exit 1`

// dumpKernelStacks makes the kernel log the stacks of its blocked tasks, then
// prints the kernel log. It needs a privileged container. The k3s image has no
// dmesg, and cat follows /dev/kmsg, so a timeout (exit code 124) ends it.
const dumpKernelStacks = `echo w > /proc/sysrq-trigger
triggered=$?
timeout 2 cat /dev/kmsg
[ $? -eq 124 ] && exit $triggered
exit 1`

// Container is the part of a testcontainers container that Save reads.
type Container interface {
	Logs(ctx context.Context) (io.ReadCloser, error)
	CopyFileFromContainer(ctx context.Context, path string) (io.ReadCloser, error)
	Exec(ctx context.Context, cmd []string, options ...tcexec.ProcessOption) (int, io.Reader, error)
}

// Save writes the cluster's logs, processes, containerd stacks and kernel log to
// dir, as far as it can.
func Save(ctx context.Context, c Container, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	processesErr := saveOutput(ctx, c, filepath.Join(dir, "processes.txt"), "ps -o pid,ppid,stat,args")
	stacksErr := saveOutput(ctx, c, filepath.Join(dir, "containerd-stacks.log"), dumpStacks)
	kernelErr := saveOutput(ctx, c, filepath.Join(dir, "kernel.log"), dumpKernelStacks)

	// Logs last, to include the stack dump.
	logs, logsErr := c.Logs(ctx)
	containerd, containerdErr := c.CopyFileFromContainer(ctx, containerdLog)
	return errors.Join(
		processesErr,
		stacksErr,
		kernelErr,
		write(filepath.Join(dir, "k3s.log"), logs, logsErr),
		write(filepath.Join(dir, "containerd.log"), containerd, containerdErr),
	)
}

// saveOutput writes the output of script, run in the container, to path.
func saveOutput(ctx context.Context, c Container, path, script string) error {
	code, out, err := c.Exec(ctx, []string{"sh", "-c", script}, tcexec.Multiplexed())
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	writeErr := write(path, io.NopCloser(out), nil)
	if code != 0 {
		return errors.Join(fmt.Errorf("%s: exit code %d", filepath.Base(path), code), writeErr)
	}
	return writeErr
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
