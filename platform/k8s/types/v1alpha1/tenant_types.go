package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster

type Tenant struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              TenantSpec   `json:"spec,omitempty"`
	Status            TenantStatus `json:"status,omitempty"`
}

type TenantSpec struct {
	// Namespace is the Kubernetes namespace where agent pods for this tenant run.
	// The TenantReconciler creates this namespace if it does not exist.
	// +kubebuilder:validation:Required
	Namespace string `json:"namespace"`
	// IsolationTier is shared or dedicated. It is accepted but not acted on:
	// dedicated isolates a tenant no more than shared does. On CF, isolation is set
	// for the whole operator with CF_ISOLATION_TIER.
	// +kubebuilder:validation:Enum=shared;dedicated
	IsolationTier string `json:"isolationTier"`
	// MessageBus says which message bus the tenant's agents use. The operator runs
	// no NATS or Kafka broker. Always set it: a Tenant without it never becomes
	// ready.
	MessageBus TenantBusSpec `json:"messageBus,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="!(self.type == 'a2a' && has(self.dedicated) && self.dedicated)",message="dedicated A2A gateways are not supported yet: set dedicated to false and run the gateway yourself"
type TenantBusSpec struct {
	// Type is the message bus implementation.
	// a2a: agent Pods get the MUTO_A2A_GATEWAY and MUTO_A2A_TOKEN variables.
	// nats and kafka: accepted but not acted on.
	// +kubebuilder:validation:Enum=nats;kafka;a2a
	Type string `json:"type"`
	// Dedicated must not be true with type a2a: Muto does not create gateways.
	// Ignored for nats and kafka.
	Dedicated bool `json:"dedicated,omitempty"`
}

type TenantStatus struct {
	// Ready is true once the tenant namespace exists. No RBAC, quotas, network
	// policies or message broker are created.
	Ready bool `json:"ready,omitempty"`
}

// +kubebuilder:object:root=true

type TenantList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Tenant `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Tenant{}, &TenantList{})
}
