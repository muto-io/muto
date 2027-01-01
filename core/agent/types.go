// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"errors"
	"time"
)

// ErrNotReady means the adapter is still preparing the agent; retry shortly.
var ErrNotReady = errors.New("agent not ready to spawn")

type Phase string

const (
	PhasePending     Phase = "Pending"
	PhaseRunning     Phase = "Running"
	PhaseSucceeded   Phase = "Succeeded"
	PhaseFailed      Phase = "Failed"
	PhaseTerminating Phase = "Terminating"
)

func (p Phase) IsTerminal() bool {
	return p == PhaseSucceeded || p == PhaseFailed
}

type TriggerType string

const (
	TriggerEvent  TriggerType = "event"
	TriggerCron   TriggerType = "cron"
	TriggerManual TriggerType = "manual"
)

type AgentRole struct {
	Role        string
	Image       string  // container image ref; see the adapter for how it is used
	Command     string  // CF: task command to run on runner app
	MaxReplicas int32
}

type Trigger struct {
	Type   TriggerType
	Source string
}

type MessageBusConfig struct {
	Topic string
	Type  string // mirrors TenantBusSpec.Type, e.g. "a2a"; "" means no special handling
}

type Spec struct {
	TenantRef          string
	Trigger            Trigger
	Agents             []AgentRole
	MessageBus         MessageBusConfig
	TTLAfterCompletion int32
	Name               string            // unique instance hint, e.g. "<job>-<role>-<replica>"
	Namespace          string            // k8s target namespace hint; ignored by non-k8s adapters
	Labels             map[string]string // k8s pod labels hint; ignored by non-k8s adapters
	// JobID is the originating AgentJob's name; empty when spawned outside a
	// CRD-backed job (e.g. via the MCP scheduler).
	JobID string
	// JobUID is that AgentJob's UID. Empty outside a CRD-backed job.
	JobUID string
}

// Owner names the job an agent ID was recorded for.
type Owner struct {
	Namespace string
	Job       string
	UID       string
}

type Status struct {
	Phase        Phase
	ActiveAgents int32
	StartedAt    *time.Time
	CompletedAt  *time.Time
}

type Job struct {
	ID       string
	TenantID string
	Spec     Spec
	Status   Status
}

type EventType string

const (
	EventStarted   EventType = "Started"
	EventCompleted EventType = "Completed"
	EventFailed    EventType = "Failed"
)

type Event struct {
	AgentID string
	Type    EventType
	Message string
}

type MsgHandler func(topic string, data []byte) error
