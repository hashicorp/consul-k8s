// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package residentmesh

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	consulv1 "github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

func validate(mesh *consulv1.ResidentMesh) error {
	spec := mesh.Spec
	u, s := spec.Rollout.MaxUnavailablePerNode, spec.Rollout.MaxSurgePerNode
	if spec.ReplicasPerNode < 1 || spec.ReplicasPerNode > 8 || u < 0 || u > spec.ReplicasPerNode || s < 0 || s > 8 ||
		(u == 0 && s == 0) || spec.Rollout.MaxNodesInParallel < 1 || spec.Rollout.MinReadySeconds < 0 ||
		spec.Rollout.DrainDelaySeconds < 0 || spec.Rollout.ProgressDeadlineSeconds < 1 {
		return fmt.Errorf("invalid ResidentMesh replica or rollout configuration")
	}
	if err := validateUpstreamResilience(&spec.UpstreamResilience); err != nil {
		return err
	}
	pod := spec.Template.Spec
	if len(validation.IsValidLabelValue(mesh.Name)) != 0 {
		return fmt.Errorf("ResidentMesh name %q must be usable as a pod label", mesh.Name)
	}
	if pod.NodeName != "" || pod.HostNetwork || len(pod.Containers) == 0 ||
		(pod.RestartPolicy != "" && pod.RestartPolicy != corev1.RestartPolicyAlways) {
		return fmt.Errorf("ResidentMesh requires a schedulable pod template with its own network and restartPolicy Always")
	}
	for _, containers := range [][]corev1.Container{pod.InitContainers, pod.Containers} {
		for _, container := range containers {
			for _, arg := range append(container.Command[:len(container.Command):len(container.Command)], container.Args...) {
				name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
				if strings.HasPrefix(arg, "-") && name == constants.FlagUpstreamResilience {
					return fmt.Errorf("set spec.upstreamResilience instead of -%s in the pod template", constants.FlagUpstreamResilience)
				}
			}
			for _, port := range container.Ports {
				if port.HostPort != 0 {
					return fmt.Errorf("ResidentMesh pod templates do not support host ports")
				}
			}
		}
	}
	return nil
}

// validateUpstreamResilience repeats the CRD schema checks that the API server
// cannot express (positive durations) or may not have applied (older CRDs).
func validateUpstreamResilience(u *consulv1.ResidentMeshUpstreamResilience) error {
	if n := u.Retries.NumRetries; n != nil && (*n < 0 || *n > 5) {
		return fmt.Errorf("upstreamResilience.retries.numRetries must be between 0 and 5")
	}
	for _, cond := range u.Retries.RetryOn {
		switch cond {
		case "connect-failure", "refused-stream", "reset-before-request":
		default:
			return fmt.Errorf("upstreamResilience.retries.retryOn %q is not allowed", cond)
		}
	}
	od := u.OutlierDetection
	if n := od.ConsecutiveLocalOriginFailures; n != nil && (*n < 1 || *n > 100) {
		return fmt.Errorf("upstreamResilience.outlierDetection.consecutiveLocalOriginFailures must be between 1 and 100")
	}
	if n := od.MaxEjectionPercent; n != nil && (*n < 0 || *n > 100) {
		return fmt.Errorf("upstreamResilience.outlierDetection.maxEjectionPercent must be between 0 and 100")
	}
	if (od.Interval != nil && od.Interval.Duration <= 0) || (od.BaseEjectionTime != nil && od.BaseEjectionTime.Duration <= 0) {
		return fmt.Errorf("upstreamResilience.outlierDetection durations must be positive")
	}
	return nil
}

func podRevision(mesh *consulv1.ResidentMesh) (string, error) {
	data, err := json.Marshal(replicaSpec(mesh))
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return fmt.Sprintf("%x", hash[:5]), nil
}

func nodeHash(node string) string {
	hash := sha256.Sum256([]byte(node))
	return fmt.Sprintf("%x", hash[:8])
}

func replicaName(mesh, node, suffix string) string {
	suffix = "-" + nodeHash(node) + "-" + suffix
	return strings.TrimRight(mesh[:min(len(mesh), 63-len(suffix))], "-.") + suffix
}

func podSlot(pod *corev1.Pod) int {
	slot, err := strconv.Atoi(pod.Labels[constants.LabelResidentMeshSlot])
	if err != nil || slot < 0 {
		return 8
	}
	return slot
}

func replicaSpec(mesh *consulv1.ResidentMesh) *corev1.PodTemplateSpec {
	spec := mesh.Spec.Template.DeepCopy()
	if spec.Spec.NodeSelector == nil {
		spec.Spec.NodeSelector = make(map[string]string)
	}
	for k, v := range mesh.Spec.NodeSelector {
		spec.Spec.NodeSelector[k] = v
	}
	spec.Spec.Tolerations = append(spec.Spec.Tolerations, mesh.Spec.Tolerations...)
	for _, t := range []corev1.Toleration{
		{Key: corev1.TaintNodeNotReady, Effect: corev1.TaintEffectNoExecute, Operator: corev1.TolerationOpExists},
		{Key: corev1.TaintNodeUnreachable, Effect: corev1.TaintEffectNoExecute, Operator: corev1.TolerationOpExists},
		{Key: corev1.TaintNodeUnschedulable, Effect: corev1.TaintEffectNoSchedule, Operator: corev1.TolerationOpExists},
	} {
		if !tolerated(corev1.Taint{Key: t.Key, Effect: t.Effect}, spec.Spec.Tolerations) {
			spec.Spec.Tolerations = append(spec.Spec.Tolerations, t)
		}
	}
	if mesh.Spec.PriorityClassName != "" {
		spec.Spec.PriorityClassName = mesh.Spec.PriorityClassName
	}
	spec.Spec.RestartPolicy = corev1.RestartPolicyAlways
	grace := int64(mesh.Spec.Rollout.DrainDelaySeconds) + 20
	if ptr.Deref(spec.Spec.TerminationGracePeriodSeconds, 0) < grace {
		spec.Spec.TerminationGracePeriodSeconds = ptr.To(grace)
	}
	// Part of the revision hash: changing spec.upstreamResilience rolls out the pods.
	resilience, err := json.Marshal(mesh.Spec.UpstreamResilience)
	if err != nil {
		resilience = []byte("{}")
	}
	for i := range spec.Spec.Containers {
		c := &spec.Spec.Containers[i]
		filtered := c.Env[:0]
		for _, item := range c.Env {
			switch item.Name {
			case constants.EnvResidentMeshSlot, constants.EnvResidentMeshDrainDelay, constants.EnvResidentMeshUpstreamResilience:
			default:
				filtered = append(filtered, item)
			}
		}
		c.Env = append(filtered,
			corev1.EnvVar{
				Name: constants.EnvResidentMeshSlot,
				ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: "metadata.labels['" + constants.LabelResidentMeshSlot + "']",
				}},
			},
			corev1.EnvVar{
				Name:  constants.EnvResidentMeshDrainDelay,
				Value: strconv.FormatInt(int64(mesh.Spec.Rollout.DrainDelaySeconds), 10) + "s",
			},
			corev1.EnvVar{Name: constants.EnvResidentMeshUpstreamResilience, Value: string(resilience)},
		)
	}
	return spec
}

func (r *Controller) createReplica(ctx context.Context, mesh *consulv1.ResidentMesh, node *corev1.Node, slot int, revision string) error {
	template := replicaSpec(mesh)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: mesh.Namespace, Name: replicaName(mesh.Name, node.Name, fmt.Sprintf("%d-%s", slot, revision)),
			Labels: template.Labels, Annotations: template.Annotations,
		},
		Spec: template.Spec,
	}
	if pod.Labels == nil {
		pod.Labels = make(map[string]string)
	}
	if pod.Annotations == nil {
		pod.Annotations = make(map[string]string)
	}
	pod.Labels[constants.LabelResidentMeshName] = mesh.Name
	pod.Labels[constants.LabelResidentMeshSlot] = strconv.Itoa(slot)
	pod.Labels[constants.LabelResidentMeshNodeHash] = nodeHash(node.Name)
	pod.Labels[constants.LabelResidentMeshRevision] = revision
	pod.Annotations[constants.AnnotationResidentMeshNode] = node.Name
	pod.Annotations[constants.AnnotationInject] = "false"
	if pod.Spec.Affinity == nil {
		pod.Spec.Affinity = &corev1.Affinity{}
	}
	if pod.Spec.Affinity.NodeAffinity == nil {
		pod.Spec.Affinity.NodeAffinity = &corev1.NodeAffinity{}
	}
	affinity := pod.Spec.Affinity.NodeAffinity
	if affinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		affinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{
			NodeSelectorTerms: []corev1.NodeSelectorTerm{{}},
		}
	}
	for i := range affinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
		term := &affinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[i]
		term.MatchFields = append(term.MatchFields, corev1.NodeSelectorRequirement{
			Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{node.Name},
		})
	}
	if err := controllerutil.SetControllerReference(mesh, pod, r.Scheme(), controllerutil.WithBlockOwnerDeletion(false)); err != nil {
		return err
	}
	return r.Create(ctx, pod)
}

func tolerated(taint corev1.Taint, tolerations []corev1.Toleration) bool {
	for _, toleration := range tolerations {
		if toleration.ToleratesTaint(klog.Background(), &taint, false) {
			return true
		}
	}
	return false
}

func nodeEligible(template *corev1.PodTemplateSpec, node *corev1.Node) bool {
	if node.DeletionTimestamp != nil || !labels.SelectorFromSet(template.Spec.NodeSelector).Matches(labels.Set(node.Labels)) {
		return false
	}
	for _, taint := range node.Spec.Taints {
		// NoSchedule stops new replicas; existing pods remain on cordoned nodes.
		if taint.Effect != corev1.TaintEffectPreferNoSchedule && !tolerated(taint, template.Spec.Tolerations) {
			return false
		}
	}
	return true
}

func terminal(pod *corev1.Pod) bool {
	return pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded
}

func available(mesh *consulv1.ResidentMesh, node *corev1.Node, pod *corev1.Pod, now time.Time) bool {
	if pod.DeletionTimestamp != nil || terminal(pod) || pod.Spec.NodeName != node.Name || pod.Status.PodIP == "" {
		return false
	}
	for _, cond := range node.Status.Conditions {
		if cond.Type == corev1.NodeReady && cond.Status != corev1.ConditionTrue {
			return false
		}
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
			return mesh.Spec.Rollout.MinReadySeconds == 0 || (!cond.LastTransitionTime.IsZero() &&
				now.Sub(cond.LastTransitionTime.Time) >= time.Duration(mesh.Spec.Rollout.MinReadySeconds)*time.Second)
		}
	}
	return false
}
