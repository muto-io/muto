package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

type AgentFleet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AgentFleetSpec   `json:"spec,omitempty"`
	Status            AgentFleetStatus `json:"status,omitempty"`
}

type AgentFleetSpec struct {
	// TenantRef is accepted but not acted on.
	TenantRef string `json:"tenantRef"`
	// JobRefs lists AgentJobs in the fleet's namespace to count. The fleet does
	// not start, cancel or delete them.
	JobRefs []string `json:"jobRefs,omitempty"`
}

type AgentFleetStatus struct {
	// TotalJobs is the number of jobs in jobRefs that exist. The counts are
	// updated only when the fleet changes, so they can be out of date.
	TotalJobs int32 `json:"totalJobs,omitempty"`
	// RunningJobs is the number of those jobs in Running phase, as of the last
	// change to the fleet.
	RunningJobs int32 `json:"runningJobs,omitempty"`
	// CompletedJobs is the number of those jobs in Succeeded or Failed phase, as
	// of the last change to the fleet.
	CompletedJobs int32 `json:"completedJobs,omitempty"`
}

// +kubebuilder:object:root=true

type AgentFleetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentFleet `json:"items"`
}

func init() {
	SchemeBuilder.Register(&AgentFleet{}, &AgentFleetList{})
}
