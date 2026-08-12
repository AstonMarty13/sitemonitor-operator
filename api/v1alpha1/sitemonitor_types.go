/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	// ConditionAvailable is set once the backing Deployment reports at least
	// one ready replica.
	ConditionAvailable = "Available"
	// ConditionProgressing is set while owned resources are being created or
	// updated towards the desired state.
	ConditionProgressing = "Progressing"
	// ConditionDegraded is set when the desired state cannot be reached.
	ConditionDegraded = "Degraded"
)

// SiteMonitorSpec defines the desired state of SiteMonitor.
type SiteMonitorSpec struct {
	// sites is the list of URLs to poll. Each entry must be an absolute http
	// or https URL.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=200
	// +kubebuilder:validation:items:Pattern=`^https?://`
	// +required
	Sites []string `json:"sites"`

	// interval is the delay between two checks of the same site.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^([0-9]+(s|m|h))+$`
	// +kubebuilder:default="30s"
	// +optional
	Interval *metav1.Duration `json:"interval,omitempty"`

	// timeout bounds each individual HTTP request. It should be shorter than
	// interval so a hanging site cannot delay the next round of checks.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:Pattern=`^([0-9]+(s|m|h))+$`
	// +kubebuilder:default="5s"
	// +optional
	Timeout *metav1.Duration `json:"timeout,omitempty"`

	// replicas is the number of dashboard pods to run.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=10
	// +kubebuilder:default=1
	// +optional
	Replicas *int32 `json:"replicas,omitempty"`

	// image is the gocheck container image to deploy.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:default="ghcr.io/astonmarty13/gocheck:latest"
	// +optional
	Image string `json:"image,omitempty"`

	// resources are the compute resources applied to the dashboard container.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
}

// SiteMonitorStatus defines the observed state of SiteMonitor.
type SiteMonitorStatus struct {
	// INSERT ADDITIONAL STATUS FIELD - define observed state of cluster
	// Important: Run "make" to regenerate code after modifying this file

	// For Kubernetes API conventions, see:
	// https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

	// conditions represent the current state of the SiteMonitor resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	//
	// Standard condition types include:
	// - "Available": the resource is fully functional
	// - "Progressing": the resource is being created or updated
	// - "Degraded": the resource failed to reach or maintain its desired state
	//
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// observedSites is the number of URLs in the spec that the controller has
	// written to the dashboard's configuration.
	// +optional
	ObservedSites int32 `json:"observedSites,omitempty"`

	// readyReplicas is the number of dashboard pods currently ready, copied
	// from the backing Deployment.
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// observedGeneration is the .metadata.generation this status was computed
	// from. A value behind .metadata.generation means the spec changed and the
	// controller has not caught up yet.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=sm
// +kubebuilder:printcolumn:name="Sites",type=integer,JSONPath=`.status.observedSites`
// +kubebuilder:printcolumn:name="Ready",type=integer,JSONPath=`.status.readyReplicas`
// +kubebuilder:printcolumn:name="Available",type=string,JSONPath=`.status.conditions[?(@.type=="Available")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// SiteMonitor is the Schema for the sitemonitors API
type SiteMonitor struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of SiteMonitor
	// +required
	Spec SiteMonitorSpec `json:"spec"`

	// status defines the observed state of SiteMonitor
	// +optional
	Status SiteMonitorStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// SiteMonitorList contains a list of SiteMonitor
type SiteMonitorList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []SiteMonitor `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &SiteMonitor{}, &SiteMonitorList{})
		return nil
	})
}
