// SPDX-License-Identifier: Apache-2.0
package tools

import (
	"context"
	"fmt"

	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/core/scheduler"
	"github.com/muto-io/muto/core/tenant"
)

type Handlers struct {
	sched  scheduler.Scheduler
	Limits Limits
}

func NewHandlers(sched scheduler.Scheduler) *Handlers {
	return &Handlers{sched: sched}
}

func (h *Handlers) ScheduleAgentJob(ctx context.Context, jobID, tenantID, image, triggerSource string, ttl int32) error {
	if err := checkID("job_id", jobID); err != nil {
		return err
	}
	if err := h.Limits.checkTenant(tenantID); err != nil {
		return err
	}
	if err := h.Limits.checkImage(image); err != nil {
		return err
	}
	if h.Limits.TenantExists != nil {
		if err := h.Limits.TenantExists(ctx, tenantID); err != nil {
			return fmt.Errorf("tenant %q: %w", tenantID, err)
		}
	}
	topic := tenant.TopicPrefix(tenantID) + jobID
	job := &agent.Job{
		ID:       jobID,
		TenantID: tenantID,
		Spec: agent.Spec{
			TenantRef: tenantID,
			Trigger:   agent.Trigger{Type: agent.TriggerEvent, Source: triggerSource},
			Agents: []agent.AgentRole{
				{Role: "worker", Image: image, MaxReplicas: 1},
			},
			MessageBus:         agent.MessageBusConfig{Topic: topic},
			TTLAfterCompletion: ttl,
		},
	}
	return h.sched.Schedule(ctx, job)
}

func (h *Handlers) GetJobStatus(ctx context.Context, jobID string) (*agent.Status, error) {
	st, err := h.sched.Status(ctx, jobID)
	if err != nil {
		return nil, fmt.Errorf("get status: %w", err)
	}
	return st, nil
}

func (h *Handlers) CancelJob(ctx context.Context, jobID string) error {
	return h.sched.Cancel(ctx, jobID)
}

func (h *Handlers) ListActiveAgents(ctx context.Context, tenantID string) ([]*agent.Job, error) {
	if err := h.Limits.checkTenant(tenantID); err != nil {
		return nil, err
	}
	return h.sched.ListActive(ctx, tenantID)
}

// TenantInfo is returned by DescribeTenant.
type TenantInfo struct {
	TenantID   string `json:"tenantId"`
	ActiveJobs int    `json:"activeJobs"`
	Note       string `json:"note"`
}

// DescribeTenant returns observable info about a tenant from the scheduler's perspective.
// Full tenant configuration (isolation tier, bus type) lives in the Tenant CR - check
// `kubectl get tenant <id>` for complete details.
func (h *Handlers) DescribeTenant(ctx context.Context, tenantID string) (*TenantInfo, error) {
	jobs, err := h.ListActiveAgents(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list active: %w", err)
	}
	return &TenantInfo{
		TenantID:   tenantID,
		ActiveJobs: len(jobs),
		Note:       "For isolation tier and bus config, check the Tenant CR: kubectl get tenant " + tenantID,
	}, nil
}
