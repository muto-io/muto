package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="ActiveAgents",type=integer,JSONPath=".status.activeAgents"

type AgentJob struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AgentJobSpec   `json:"spec,omitempty"`
	Status            AgentJobStatus `json:"status,omitempty"`
}

type AgentJobSpec struct {
	// TenantRef is the name of the Tenant that owns this job. No agents are
	// started unless the job is in that Tenant's spec.namespace.
	TenantRef string `json:"tenantRef"`
	// Trigger is accepted but not acted on: every job starts right away, once.
	Trigger TriggerSpec `json:"trigger"`
	// Agents lists the agent roles to spawn for this job.
	// At least one agent role is required.
	// +kubebuilder:validation:MinItems=1
	Agents []AgentRoleSpec `json:"agents"`
	// MessageBus holds the message bus topic passed to the agents.
	MessageBus JobBusSpec `json:"messageBus,omitempty"`
	// TTLAfterCompletion is the number of seconds to wait after the job
	// reaches a terminal phase (Succeeded or Failed) before deleting it
	// and all associated pods. 0 means no automatic cleanup.
	// +kubebuilder:validation:Minimum=0
	TTLAfterCompletion int32 `json:"ttlAfterCompletion,omitempty"`
}

type TriggerSpec struct {
	// Type is event, cron or manual. It is accepted but not acted on: every job
	// starts right away, once. Use manual.
	// +kubebuilder:validation:Enum=event;cron;manual
	Type string `json:"type"`
	// Source is accepted but not acted on.
	Source string `json:"source,omitempty"`
}

type AgentRoleSpec struct {
	// Role is the functional name of this agent (e.g. "coordinator", "worker").
	// Used to label pods and derive runner app names on CF.
	Role string `json:"role"`
	// Image is the agent's container image. Required when MUTO_PLATFORM=k8s.
	// On CF, a staged app muto-<tenant>-<role> takes precedence over it.
	Image string `json:"image,omitempty"`
	// Command is the task command to run on the CF runner app.
	// Required when MUTO_PLATFORM=cf.
	Command string `json:"command,omitempty"`
	// MaxReplicas is the number of agents started for this entry. All of them are
	// started at once. Defaults to 1 if unset.
	// +kubebuilder:validation:Minimum=1
	MaxReplicas int32 `json:"maxReplicas,omitempty"`
}

type JobBusSpec struct {
	// Topic is passed unchanged to agent Pods as MUTO_MESSAGEBUS_TOPIC. No tenant
	// prefix is added and there is no default. It is not passed on CF.
	Topic string `json:"topic,omitempty"`
}

type AgentJobStatus struct {
	// Phase is the current lifecycle phase of the AgentJob.
	// Empty: the operator has not accepted the job, for example because its Tenant
	// does not exist or has another namespace.
	// Pending: agents are being created.
	// Running: all agents were created.
	// Succeeded: every agent finished successfully.
	// Failed: every agent finished and at least one failed.
	// Terminating: ttlAfterCompletion has passed and agents are being deleted.
	// +kubebuilder:validation:Enum=Pending;Running;Succeeded;Failed;Terminating
	Phase string `json:"phase,omitempty"`
	// ActiveAgents is the number of agents started. It is not reduced as agents
	// finish, and is removed when the job finishes.
	ActiveAgents int32 `json:"activeAgents,omitempty"`
	// StartedAt is the time the job transitioned to Running.
	StartedAt *metav1.Time `json:"startedAt,omitempty"`
	// CompletedAt is the time the job reached a terminal phase.
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`
	// AgentIDs holds the opaque platform-adapter-returned identifier for
	// every agent instance spawned for this job (one per replica). The
	// reconciler uses these to poll status and terminate agents without
	// depending on any platform-specific lookup mechanism.
	AgentIDs []string `json:"agentIDs,omitempty"`
	// AgentKeys holds the "<role>/<replica>" key of each entry in AgentIDs, in
	// the same order, so a retried spawn reuses the right agent even if
	// spec.agents was edited in between.
	AgentKeys []string `json:"agentKeys,omitempty"`
	// AgentResults maps each finished agent ID to "Succeeded" or "Failed".
	AgentResults map[string]string `json:"agentResults,omitempty"`
}

// +kubebuilder:object:root=true

type AgentJobList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentJob `json:"items"`
}

func init() {
	SchemeBuilder.Register(&AgentJob{}, &AgentJobList{})
}
