package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=rvmcp
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.spec.vmNamespace`
// +kubebuilder:printcolumn:name="VM",type=string,JSONPath=`.spec.vmName`
// +kubebuilder:printcolumn:name="Bytes",type=integer,JSONPath=`.spec.checkpoint.size`
// +kubebuilder:printcolumn:name="Expires",type=date,JSONPath=`.status.expiresAt`

type VirtualMachineCheckpoint struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              VirtualMachineCheckpointSpec   `json:"spec"`
	Status            VirtualMachineCheckpointStatus `json:"status,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a retained checkpoint is immutable"
type VirtualMachineCheckpointSpec struct {
	VMNamespace string     `json:"vmNamespace"`
	VMName      string     `json:"vmName"`
	VMUID       string     `json:"vmUID"`
	Image       string     `json:"image"`
	Checkpoint  Checkpoint `json:"checkpoint"`
}

type VirtualMachineCheckpointStatus struct {
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
}

// +kubebuilder:object:root=true
type VirtualMachineCheckpointList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []VirtualMachineCheckpoint `json:"items"`
}
