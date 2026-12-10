// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// ResidentMeshKind is the Kind string for the ResidentMesh CRD.
	ResidentMeshKind = "ResidentMesh"

	// ResidentMeshConditionAvailable is true when every eligible node has at least
	// replicasPerNode - maxUnavailablePerNode Ready node-proxy pods.
	ResidentMeshConditionAvailable = "Available"
	// ResidentMeshConditionProgressing reports whether a rollout is in progress, complete or stalled.
	ResidentMeshConditionProgressing = "Progressing"
	// ResidentMeshConditionDegraded is true when a node is below replicasPerNode - maxUnavailablePerNode
	// Ready node-proxy pods for a reason other than a controller-initiated change.
	ResidentMeshConditionDegraded = "Degraded"

	// ResidentMeshNodePhaseHealthy and the other phases are the values of ResidentMeshNodeStatus.Phase.
	ResidentMeshNodePhaseHealthy    = "Healthy"
	ResidentMeshNodePhaseRollingOut = "RollingOut"
	ResidentMeshNodePhaseDegraded   = "Degraded"
	ResidentMeshNodePhaseBlocked    = "Blocked"
	ResidentMeshNodePhasePending    = "Pending"
)

func init() {
	SchemeBuilder.Register(&ResidentMesh{}, &ResidentMeshList{})
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced,shortName=rmesh
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Desired",type=integer,JSONPath=`.status.replicas.desired`,description="Desired node-proxy pods across all eligible nodes."
// +kubebuilder:printcolumn:name="Ready",type=integer,JSONPath=`.status.replicas.ready`,description="Node-proxy pods Ready for at least minReadySeconds."
// +kubebuilder:printcolumn:name="Updated",type=integer,JSONPath=`.status.replicas.updated`,description="Node-proxy pods at the target revision."
// +kubebuilder:printcolumn:name="Available",type=string,JSONPath=`.status.conditions[?(@.type=="Available")].status`,description="Whether every node has enough Ready node-proxy pods."
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// ResidentMesh runs replicasPerNode active-active resident node-proxy pods on every
// eligible node and rolls them out without leaving a node with fewer than
// replicasPerNode - maxUnavailablePerNode Ready proxies.
type ResidentMesh struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ResidentMeshSpec   `json:"spec"`
	Status ResidentMeshStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ResidentMeshList contains a list of ResidentMesh.
type ResidentMeshList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ResidentMesh `json:"items"`
}

// ResidentMeshSpec defines the desired state of ResidentMesh.
// +kubebuilder:validation:XValidation:rule="self.rollout.maxUnavailablePerNode <= self.replicasPerNode",message="rollout.maxUnavailablePerNode must be <= replicasPerNode"
// +kubebuilder:validation:XValidation:rule="self.rollout.maxUnavailablePerNode + self.rollout.maxSurgePerNode >= 1",message="rollout.maxUnavailablePerNode + rollout.maxSurgePerNode must be >= 1, otherwise a rollout can never progress"
type ResidentMeshSpec struct {
	// ReplicasPerNode is the number of node-proxy pods kept on every eligible node.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=8
	// +kubebuilder:default=2
	ReplicasPerNode int32 `json:"replicasPerNode"`

	// NodeSelector restricts the nodes that run node-proxy pods.
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// Tolerations are added to the node-proxy pods and decide which tainted nodes are eligible.
	// Tolerations for unreachable, not-ready and cordoned nodes are added when not specified.
	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`

	// PriorityClassName of the node-proxy pods. Overrides the template's priorityClassName when set.
	// +optional
	PriorityClassName string `json:"priorityClassName,omitempty"`

	// Template is the node-proxy pod template.
	// +kubebuilder:validation:Schemaless
	// +kubebuilder:validation:Type=object
	// +kubebuilder:pruning:PreserveUnknownFields
	Template corev1.PodTemplateSpec `json:"template"`

	// Rollout controls how node-proxy pods are replaced.
	// +kubebuilder:default={}
	// +optional
	Rollout ResidentMeshRollout `json:"rollout"`

	// Paused stops rollouts and scale-downs. Missing or failed pods are still recreated.
	// +optional
	Paused bool `json:"paused,omitempty"`

	// UpstreamResilience configures how node-proxy pods retry and eject the node-proxy
	// replicas of a destination. It is passed to every node-proxy pod, so changes roll out
	// under rollout.maxUnavailablePerNode. Explicit ServiceRouter retries and upstream
	// PassiveHealthCheck settings in Consul take precedence.
	// +kubebuilder:default={}
	// +optional
	UpstreamResilience ResidentMeshUpstreamResilience `json:"upstreamResilience"`
}

// ResidentMeshUpstreamResilience configures retries and outlier detection for connections
// from node-proxy pods to the node-proxy replicas of a destination.
type ResidentMeshUpstreamResilience struct {
	// Retries retries a request on another replica when the connection to the chosen one fails.
	// +kubebuilder:default={}
	// +optional
	Retries ResidentMeshRetries `json:"retries"`

	// OutlierDetection ejects a replica locally after consecutive connection failures,
	// without waiting for Consul health checks.
	// +kubebuilder:default={}
	// +optional
	OutlierDetection ResidentMeshOutlierDetection `json:"outlierDetection"`
}

// ResidentMeshRetries configures retries to another node-proxy replica.
type ResidentMeshRetries struct {
	// Enabled turns on the default retry policy for upstream routes and connect attempts
	// for TCP upstreams.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// NumRetries is the number of retries after the first attempt. TCP upstreams get
	// 1 + numRetries connect attempts.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=5
	// +kubebuilder:default=2
	// +optional
	NumRetries *int32 `json:"numRetries,omitempty"`

	// RetryOn lists the conditions that trigger a retry. Only conditions where the request
	// has not reached the destination application are allowed.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:items:Enum=connect-failure;refused-stream;reset-before-request
	// +kubebuilder:default={"connect-failure","refused-stream","reset-before-request"}
	// +optional
	RetryOn []string `json:"retryOn,omitempty"`
}

// ResidentMeshOutlierDetection configures local ejection of failing node-proxy replicas.
type ResidentMeshOutlierDetection struct {
	// Enabled turns on outlier detection for upstream clusters that have no PassiveHealthCheck.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// ConsecutiveLocalOriginFailures is the number of consecutive connection failures or
	// resets that eject a replica. Application 5xx responses are not counted.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +kubebuilder:default=2
	// +optional
	ConsecutiveLocalOriginFailures *int32 `json:"consecutiveLocalOriginFailures,omitempty"`

	// Interval between ejection sweeps.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:default="1s"
	// +optional
	Interval *metav1.Duration `json:"interval,omitempty"`

	// BaseEjectionTime is how long a replica is ejected, multiplied by the number of times
	// it has been ejected.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:default="10s"
	// +optional
	BaseEjectionTime *metav1.Duration `json:"baseEjectionTime,omitempty"`

	// MaxEjectionPercent is the maximum percentage of a destination's replicas that can be
	// ejected at once.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +kubebuilder:default=50
	// +optional
	MaxEjectionPercent *int32 `json:"maxEjectionPercent,omitempty"`
}

// ResidentMeshRollout controls how node-proxy pods are replaced.
type ResidentMeshRollout struct {
	// MaxUnavailablePerNode is the number of Ready node-proxy pods a node may lose to a
	// controller-initiated change.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=1
	// +optional
	MaxUnavailablePerNode int32 `json:"maxUnavailablePerNode"`

	// MaxSurgePerNode is the number of extra node-proxy pods a node may run during a rollout.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=8
	// +kubebuilder:default=0
	// +optional
	MaxSurgePerNode int32 `json:"maxSurgePerNode"`

	// MaxNodesInParallel is the number of nodes rolled out or bootstrapped at the same time.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=1
	// +optional
	MaxNodesInParallel int32 `json:"maxNodesInParallel"`

	// MinReadySeconds is how long a node-proxy pod must be Ready before it counts as available.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=10
	// +optional
	MinReadySeconds int32 `json:"minReadySeconds"`

	// DrainDelaySeconds is how long a terminating node-proxy pod keeps serving after SIGTERM.
	// The pod grace period is at least drainDelaySeconds + 20.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=5
	// +optional
	DrainDelaySeconds int32 `json:"drainDelaySeconds"`

	// ProgressDeadlineSeconds is how long a new node-proxy pod may take to become Ready before
	// the rollout stops advancing to more nodes.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=600
	// +optional
	ProgressDeadlineSeconds int32 `json:"progressDeadlineSeconds"`
}

// ResidentMeshStatus defines the observed state of ResidentMesh.
type ResidentMeshStatus struct {
	// ObservedGeneration is the generation last reconciled.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// TargetRevision is the hash of the pod template and pod-affecting fields.
	// +optional
	TargetRevision string `json:"targetRevision,omitempty"`

	// DesiredNodes is the number of eligible nodes.
	// +optional
	DesiredNodes int32 `json:"desiredNodes"`

	// NodesAvailable is the number of nodes with at least replicasPerNode - maxUnavailablePerNode Ready pods.
	// +optional
	NodesAvailable int32 `json:"nodesAvailable"`

	// NodesUpdated is the number of nodes whose pods are all at the target revision and Ready.
	// +optional
	NodesUpdated int32 `json:"nodesUpdated"`

	// Replicas summarises node-proxy pods across all eligible nodes.
	// +optional
	Replicas ResidentMeshReplicaStatus `json:"replicas"`

	// Nodes lists the nodes that are not in a steady state. The list is bounded.
	// +kubebuilder:validation:MaxItems=50
	// +optional
	Nodes []ResidentMeshNodeStatus `json:"nodes,omitempty"`

	// Conditions are Available, Progressing and Degraded.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// ResidentMeshReplicaStatus summarises node-proxy pods across all eligible nodes.
type ResidentMeshReplicaStatus struct {
	Desired     int32 `json:"desired"`
	Ready       int32 `json:"ready"`
	Updated     int32 `json:"updated"`
	Unavailable int32 `json:"unavailable"`
}

// ResidentMeshNodeStatus is the state of one node that is not in a steady state.
type ResidentMeshNodeStatus struct {
	Name    string `json:"name"`
	Ready   int32  `json:"ready"`
	Updated int32  `json:"updated"`
	// Phase is one of Healthy, RollingOut, Degraded, Blocked or Pending.
	Phase   string `json:"phase"`
	Message string `json:"message,omitempty"`
}
