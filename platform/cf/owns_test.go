package cf_test

import (
	"context"
	"testing"

	"github.com/cloudfoundry/go-cfclient/v3/resource"
	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/platform/cf"
)

func TestCFAdapterOwnsAgent(t *testing.T) {
	client := newMockCFClient()
	client.tasks["mine"] = &resource.Task{Name: "job-worker-uid-1"}
	client.tasks["theirs"] = &resource.Task{Name: "job-worker-uid-2"}
	a := cf.NewCFAdapter(client, cf.CFAdapterConfig{})
	owner := agent.Owner{Namespace: "team", Job: "job", UID: "uid-1"}
	if got, err := a.OwnsAgent(context.Background(), "unknown", owner); err == nil || got {
		t.Errorf("a failed lookup must not grant ownership, got %v, %v", got, err)
	}
	for id, want := range map[string]bool{
		"mine":       true,
		"theirs":     false,
		"team/a-pod": false,
	} {
		got, err := a.OwnsAgent(context.Background(), id, owner)
		if err != nil || got != want {
			t.Errorf("OwnsAgent(%q) = %v, %v; want %v", id, got, err, want)
		}
	}

	client.getErr = resource.NewResourceNotFoundError()
	if got, err := a.OwnsAgent(context.Background(), "gone", owner); err != nil || !got {
		t.Errorf("OwnsAgent of a missing task = %v, %v; want true", got, err)
	}
}
