package tools_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/muto-io/muto/mcp/tools"
)

func handlers(limits tools.Limits) (*tools.Handlers, *mockScheduler) {
	sched := &mockScheduler{}
	h := tools.NewHandlers(sched)
	h.Limits = limits
	return h, sched
}

func TestScheduleRespectsLimits(t *testing.T) {
	limits := tools.Limits{
		Tenants:    []string{"acme"},
		Registries: []string{"ghcr.io/org", "docker.io/library", "localhost:5000"},
		TenantExists: func(_ context.Context, id string) error {
			if id != "acme" {
				return errors.New("no such tenant")
			}
			return nil
		},
	}
	for _, tc := range []struct {
		job, tenant, image string
		wantErr            string
	}{
		{"j", "acme", "ghcr.io/org/agent:v1", ""},
		{"j", "acme", "ghcr.io/org/agent@sha256:" + strings.Repeat("a", 64), ""},
		{"j", "acme", "busybox:1.36", ""}, // docker.io/library
		{"j", "acme", "localhost:5000/agent", ""},
		{"j", "acme", "ghcr.io/org-evil/agent", "image"},
		{"j", "acme", "ghcr.io.evil.com/org/agent", "image"},
		{"j", "acme", "someone/agent", "image"}, // docker.io/someone
		{"j", "other", "ghcr.io/org/agent", "tenant"},
		{"j", "Acme", "ghcr.io/org/agent", "tenant_id"},
		{"../x", "acme", "ghcr.io/org/agent", "job_id"},
	} {
		h, sched := handlers(limits)
		err := h.ScheduleAgentJob(context.Background(), tc.job, tc.tenant, tc.image, "manual", 0)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%+v: %v", tc, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr) || len(sched.scheduled) != 0):
			t.Errorf("%+v: err = %v, scheduled %d", tc, err, len(sched.scheduled))
		}
	}
}

func TestMissingTenantIsRefusedWithoutAllowLists(t *testing.T) {
	h, sched := handlers(tools.Limits{TenantExists: func(context.Context, string) error { return errors.New("not found") }})
	if err := h.ScheduleAgentJob(context.Background(), "j", "ghost", "img", "manual", 0); err == nil || len(sched.scheduled) != 0 {
		t.Errorf("err = %v, scheduled %d", err, len(sched.scheduled))
	}
}

func TestTenantListAppliesToReads(t *testing.T) {
	h, _ := handlers(tools.Limits{Tenants: []string{"acme"}})
	if _, err := h.ListActiveAgents(context.Background(), "other"); err == nil {
		t.Error("list_active_agents answered for a tenant that is not allowed")
	}
	if _, err := h.DescribeTenant(context.Background(), "other"); err == nil {
		t.Error("describe_tenant answered for a tenant that is not allowed")
	}
}
