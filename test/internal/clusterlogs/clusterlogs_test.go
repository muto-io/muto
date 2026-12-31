// SPDX-License-Identifier: Apache-2.0
package clusterlogs_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tcexec "github.com/testcontainers/testcontainers-go/exec"

	"github.com/muto-io/muto/test/internal/clusterlogs"
)

type fakeContainer struct {
	logsErr  error
	execCode int
	copied   string
	calls    []string
}

func (f *fakeContainer) Logs(context.Context) (io.ReadCloser, error) {
	if f.logsErr != nil {
		return nil, f.logsErr
	}
	return io.NopCloser(strings.NewReader("k3s says")), nil
}

func (f *fakeContainer) CopyFileFromContainer(_ context.Context, path string) (io.ReadCloser, error) {
	f.copied = path
	f.calls = append(f.calls, "copy containerd.log")
	return io.NopCloser(strings.NewReader("containerd says")), nil
}

func (f *fakeContainer) Exec(_ context.Context, cmd []string, _ ...tcexec.ProcessOption) (int, io.Reader, error) {
	command := strings.Join(cmd, " ")
	out := "process list"
	if strings.Contains(command, "kill -USR1") {
		f.calls = append(f.calls, "dump stacks")
		out = "goroutine 1 [running]:"
	}
	if strings.Contains(command, "/proc/sysrq-trigger") {
		out = "sysrq: Show Blocked State"
	}
	return f.execCode, strings.NewReader(out), nil
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSaveWritesContainerAndContainerdLogs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not-there-yet")
	c := &fakeContainer{}
	if err := clusterlogs.Save(context.Background(), c, dir); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "k3s.log")); got != "k3s says" {
		t.Errorf("k3s.log = %q", got)
	}
	if got := read(t, filepath.Join(dir, "containerd.log")); got != "containerd says" {
		t.Errorf("containerd.log = %q", got)
	}
	if want := "/var/lib/rancher/k3s/agent/containerd/containerd.log"; c.copied != want {
		t.Errorf("copied %q, want %q", c.copied, want)
	}
}

func TestSaveKeepsGoingWhenOneLogIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	err := clusterlogs.Save(context.Background(), &fakeContainer{logsErr: errors.New("gone")}, dir)
	if err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("error = %v, want it to mention %q", err, "gone")
	}
	if got := read(t, filepath.Join(dir, "containerd.log")); got != "containerd says" {
		t.Errorf("containerd.log = %q", got)
	}
}

func TestSaveWritesProcessesAndContainerdStacks(t *testing.T) {
	dir := t.TempDir()
	c := &fakeContainer{}
	if err := clusterlogs.Save(context.Background(), c, dir); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "processes.txt")); got != "process list" {
		t.Errorf("processes.txt = %q", got)
	}
	if got := read(t, filepath.Join(dir, "containerd-stacks.log")); got != "goroutine 1 [running]:" {
		t.Errorf("containerd-stacks.log = %q", got)
	}
	if want := []string{"dump stacks", "copy containerd.log"}; !slices.Equal(c.calls, want) {
		t.Errorf("calls = %q, want %q", c.calls, want)
	}
}

func TestSaveWritesKernelStacksOfBlockedTasks(t *testing.T) {
	dir := t.TempDir()
	if err := clusterlogs.Save(context.Background(), &fakeContainer{}, dir); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "kernel.log")); got != "sysrq: Show Blocked State" {
		t.Errorf("kernel.log = %q", got)
	}
}

func TestSaveReportsAFailingCommandAndKeepsTheLogs(t *testing.T) {
	dir := t.TempDir()
	err := clusterlogs.Save(context.Background(), &fakeContainer{execCode: 1}, dir)
	if err == nil || !strings.Contains(err.Error(), "containerd-stacks.log: exit code 1") {
		t.Errorf("error = %v, want the exit code of the stack dump", err)
	}
	if got := read(t, filepath.Join(dir, "containerd.log")); got != "containerd says" {
		t.Errorf("containerd.log = %q", got)
	}
}
