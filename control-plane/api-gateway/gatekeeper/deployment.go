// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package gatekeeper

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/go-logr/logr"
	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	gwv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/hashicorp/consul-k8s/control-plane/api-gateway/common"
	"github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
)

const (
	defaultInstances int32 = 1
)

func (g *Gatekeeper) upsertDeployment(ctx context.Context, gateway gwv1.Gateway, gcc v1alpha1.GatewayClassConfig, config common.HelmConfig) error {

	// Get Deployment if it exists.
	existingDeployment := &appsv1.Deployment{}
	exists := false

	err := g.Client.Get(ctx, g.namespacedName(gateway), existingDeployment)
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	} else if k8serrors.IsNotFound(err) {
		time.Sleep(5 * time.Second)
		err = g.ApiReader.Get(ctx, g.namespacedName(gateway), existingDeployment)
		if err != nil && !k8serrors.IsNotFound(err) {
			return err
		} else if k8serrors.IsNotFound(err) {
			g.Log.Info("No existing deployment found.")
			exists = false
		}
	} else {
		exists = true
	}

	var currentReplicas *int32
	if exists {
		currentReplicas = existingDeployment.Spec.Replicas
	}

	var replicas *int32
	if config.EnableGatewayScaling {
		scalingConfig, err := g.ReconcileScaling(ctx, gateway, gcc)
		if err != nil {
			g.Log.Error(err, "failed to reconcile scaling configuration")
			return err
		}
		replicas = resolvedDeploymentReplicas(scalingConfig, gcc, currentReplicas)
	} else {
		logScalingFeatureDisabled(g.Log, gateway)
		if err := g.DeleteHPA(ctx, gateway); err != nil {
			g.Log.Error(err, "failed to delete controller-managed HPA while scaling is disabled")
			return err
		}
		replicas = deploymentReplicas(gcc, currentReplicas)
	}

	deployment, err := g.deployment(ctx, gateway, gcc, config, replicas)
	if err != nil {
		return err
	}
	g.Log.V(1).Info("desired deployment: " + fmt.Sprintf("%+v", deployment))

	mutated := deployment.DeepCopy()
	mutator := newDeploymentMutator(deployment, mutated, existingDeployment, exists, gateway, g.Client.Scheme(), g.Log)

	result, err := controllerutil.CreateOrUpdate(ctx, g.Client, mutated, mutator)
	if err != nil {
		return err
	}

	switch result {
	case controllerutil.OperationResultCreated:
		g.Log.V(1).Info("Created Deployment")
	case controllerutil.OperationResultUpdated:
		g.Log.V(1).Info("Updated Deployment")
	case controllerutil.OperationResultNone:
		g.Log.V(1).Info("No change to deployment")
	}

	return nil
}

func (g *Gatekeeper) deleteDeployment(ctx context.Context, gwName types.NamespacedName) error {
	err := g.Client.Delete(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: gwName.Name, Namespace: gwName.Namespace}})
	if k8serrors.IsNotFound(err) {
		return nil
	}

	return err
}

func (g *Gatekeeper) deployment(ctx context.Context, gateway gwv1.Gateway, gcc v1alpha1.GatewayClassConfig, config common.HelmConfig, replicas *int32) (*appsv1.Deployment, error) {
	initContainer, err := g.initContainer(config, gateway.Name, gateway.Namespace)
	if err != nil {
		return nil, err
	}

	annotations := map[string]string{
		"consul.hashicorp.com/connect-inject":        "false",
		constants.AnnotationGatewayConsulServiceName: gateway.Name,
		constants.AnnotationGatewayKind:              "api-gateway",
	}

	metrics := common.GatewayMetricsConfig(gateway, gcc, config)

	if metrics.Enabled {
		annotations[constants.AnnotationPrometheusScrape] = "true"
		annotations[constants.AnnotationPrometheusPath] = metrics.Path
		annotations[constants.AnnotationPrometheusPort] = strconv.Itoa(metrics.Port)
	}

	volumes, mounts := volumesAndMounts(gateway)

	volumes, mounts, err = g.additionalAccessLogVolumeMount(ctx, volumes, mounts)
	if err != nil {
		g.Log.Error(err, "error fetching proxy defaults for access logs")
		return nil, err
	}

	container, err := consulDataplaneContainer(metrics, config, gcc, gateway, mounts)
	if err != nil {
		return nil, err
	}

	labels := common.LabelsForGateway(&gateway)
	if gateway.Spec.Infrastructure != nil {
		for k, v := range gateway.Spec.Infrastructure.Labels {
			if _, exists := labels[string(k)]; !exists {
				labels[string(k)] = string(v)
			}
		}
	}

	deploymentAnnotations := map[string]string{}
	if gateway.Spec.Infrastructure != nil {
		for k, v := range gateway.Spec.Infrastructure.Annotations {
			deploymentAnnotations[string(k)] = string(v)
			annotations[string(k)] = string(v)
		}
	}

	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:        gateway.Name,
			Namespace:   gateway.Namespace,
			Labels:      labels,
			Annotations: deploymentAnnotations,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: common.LabelsForGateway(&gateway),
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: annotations,
				},
				Spec: corev1.PodSpec{
					Volumes: volumes,
					InitContainers: []corev1.Container{
						initContainer,
					},
					Containers: []corev1.Container{
						container,
					},
					Affinity: &corev1.Affinity{
						PodAntiAffinity: &corev1.PodAntiAffinity{
							PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{
								{
									Weight: 1,
									PodAffinityTerm: corev1.PodAffinityTerm{
										LabelSelector: &metav1.LabelSelector{
											MatchLabels: common.LabelsForGateway(&gateway),
										},
										TopologyKey: "kubernetes.io/hostname",
									},
								},
							},
						},
					},
					NodeSelector:       gcc.Spec.NodeSelector,
					Tolerations:        gcc.Spec.Tolerations,
					ServiceAccountName: g.serviceAccountName(gateway, config),
				},
			},
		},
	}, nil
}

func mergeDeployments(log logr.Logger, gateway gwv1.Gateway, a, b *appsv1.Deployment) *appsv1.Deployment {
	if !compareDeployments(a, b) {
		// Replace template
		b.Spec.Template = a.Spec.Template
		b.Spec.Replicas = a.Spec.Replicas
	}

	// Apply probes from Gateway annotations if present
	probes, err := ProbesFromGateway(&gateway)
	if err != nil {
		log.Error(err, "failed to parse probe annotations, skipping probe configuration")
	} else if probes != nil {
		for i, c := range b.Spec.Template.Spec.Containers {
			if i > 0 { // only primary container gets managed probes
				continue
			}
			if probes.Liveness != nil {
				c.LivenessProbe = probes.Liveness.DeepCopy()
			}
			if probes.Readiness != nil {
				c.ReadinessProbe = probes.Readiness.DeepCopy()
			}
			if probes.Startup != nil {
				c.StartupProbe = probes.Startup.DeepCopy()
			}
			b.Spec.Template.Spec.Containers[i] = c
		}
	}

	return b
}

// compareDeployments determines whether two Deployments are equal for all
// of the fields that we care about. There are some differences between a
// Deployment returned by the Kubernetes API and one that we would create
// in memory which are perfectly fine. We want to ignore those differences.
func compareDeployments(a, b *appsv1.Deployment) bool {
	if !cmp.Equal(a.Spec.Template.Labels, b.Spec.Template.Labels) {
		return false
	}

	if !cmp.Equal(a.Spec.Template.Annotations, b.Spec.Template.Annotations) {
		return false
	}

	if len(b.Spec.Template.Spec.InitContainers) != len(a.Spec.Template.Spec.InitContainers) {
		return false
	}

	for i, containerA := range a.Spec.Template.Spec.InitContainers {
		containerB := b.Spec.Template.Spec.InitContainers[i]
		if !cmp.Equal(containerA.Resources.Limits, containerB.Resources.Limits) {
			return false
		}

		if !cmp.Equal(containerA.Resources.Requests, containerB.Resources.Requests) {
			return false
		}
	}

	if len(b.Spec.Template.Spec.Containers) != len(a.Spec.Template.Spec.Containers) {
		return false
	}

	for i, container := range a.Spec.Template.Spec.Containers {
		// Args carry managed settings such as -envoy-concurrency, so a change
		// must trigger a template update.
		if !cmp.Equal(container.Args, b.Spec.Template.Spec.Containers[i].Args) {
			return false
		}

		otherPorts := b.Spec.Template.Spec.Containers[i].Ports
		if len(container.Ports) != len(otherPorts) {
			return false
		}
		for j, port := range container.Ports {
			otherPort := otherPorts[j]
			if port.ContainerPort != otherPort.ContainerPort {
				return false
			}
			if port.Protocol != otherPort.Protocol {
				return false
			}
		}

		// Compare probe initialDelaySeconds for rollout restart functionality
		otherContainer := b.Spec.Template.Spec.Containers[i]

		// Compare readiness probe initialDelaySeconds
		if container.ReadinessProbe != nil && otherContainer.ReadinessProbe != nil {
			if container.ReadinessProbe.InitialDelaySeconds != otherContainer.ReadinessProbe.InitialDelaySeconds {
				return false
			}
		} else if (container.ReadinessProbe == nil) != (otherContainer.ReadinessProbe == nil) {
			return false
		}

		// Compare startup probe initialDelaySeconds
		if container.StartupProbe != nil && otherContainer.StartupProbe != nil {
			if container.StartupProbe.InitialDelaySeconds != otherContainer.StartupProbe.InitialDelaySeconds {
				return false
			}
		} else if (container.StartupProbe == nil) != (otherContainer.StartupProbe == nil) {
			return false
		}
	}

	if b.Spec.Replicas == nil && a.Spec.Replicas == nil {
		return true
	} else if b.Spec.Replicas == nil {
		return false
	} else if a.Spec.Replicas == nil {
		return false
	}

	return *b.Spec.Replicas == *a.Spec.Replicas
}

func mergeAnnotation(b *appsv1.Deployment, annotations map[string]string) {
	if b.Spec.Template.Annotations == nil {
		b.Spec.Template.Annotations = make(map[string]string)
	}
	for k, v := range annotations {
		if _, ok := b.Spec.Template.Annotations[k]; !ok {
			b.Spec.Template.Annotations[k] = v
		}
	}

}

func newDeploymentMutator(deployment, mutated, existingDeployment *appsv1.Deployment, deploymentExists bool, gateway gwv1.Gateway, scheme *runtime.Scheme, log logr.Logger) resourceMutator {
	return func() error {
		mutated = mergeDeployments(log, gateway, deployment, mutated)
		mutated.ObjectMeta.Labels = deployment.ObjectMeta.Labels
		if len(deployment.ObjectMeta.Annotations) > 0 {
			if mutated.ObjectMeta.Annotations == nil {
				mutated.ObjectMeta.Annotations = make(map[string]string)
			}
			for k, v := range deployment.ObjectMeta.Annotations {
				mutated.ObjectMeta.Annotations[k] = v
			}
		}
		if deploymentExists {
			mergeAnnotation(mutated, existingDeployment.Spec.Template.Annotations)
		}
		return ctrl.SetControllerReference(&gateway, mutated, scheme)
	}
}

func deploymentReplicas(gcc v1alpha1.GatewayClassConfig, currentReplicas *int32) *int32 {
	instanceValue := defaultInstances

	// If currentReplicas is not nil use current value when building deployment...
	if currentReplicas != nil {
		instanceValue = *currentReplicas
	} else if gcc.Spec.DeploymentSpec.DefaultInstances != nil {
		// otherwise use the default value on the GatewayClassConfig if set.
		instanceValue = *gcc.Spec.DeploymentSpec.DefaultInstances
	}

	if gcc.Spec.DeploymentSpec.MaxInstances != nil {
		// Check if the deployment replicas are greater than the maximum and lower to the maximum if so.
		maxValue := *gcc.Spec.DeploymentSpec.MaxInstances
		if instanceValue > maxValue {
			instanceValue = maxValue
		}
	}

	if gcc.Spec.DeploymentSpec.MinInstances != nil {
		// Check if the deployment replicas are less than the minimum and raise to the minimum if so.
		minValue := *gcc.Spec.DeploymentSpec.MinInstances
		if instanceValue < minValue {
			instanceValue = minValue
		}

	}
	return &instanceValue
}

// Checking whether an additional volume is required for access logs defined in the proxy-defaults.
// fetch the proxy-defaults resource and check if access logs are enabled and of type file.
func (g *Gatekeeper) additionalAccessLogVolumeMount(ctx context.Context, volumes []corev1.Volume, mounts []corev1.VolumeMount) ([]corev1.Volume, []corev1.VolumeMount, error) {

	var proxyDefaultsList v1alpha1.ProxyDefaultsList
	err := g.Client.List(ctx, &proxyDefaultsList)
	if err != nil && !k8serrors.IsNotFound(err) {
		return volumes, mounts, fmt.Errorf("error fetching proxy-defaults: %s", err.Error())
	} else if k8serrors.IsNotFound(err) {
		return volumes, mounts, nil
	}

	// If there are no proxy-defaults, return.
	if len(proxyDefaultsList.Items) == 0 {
		return volumes, mounts, nil
	}

	// Will always have only one proxy-defaults resource.
	proxyDefaults := &proxyDefaultsList.Items[0]
	if proxyDefaults.Spec.AccessLogs != nil {
		if proxyDefaults.Spec.AccessLogs.Enabled {
			if proxyDefaults.Spec.AccessLogs.Type == v1alpha1.FileLogSinkType {
				accessPath := proxyDefaults.Spec.AccessLogs.Path
				volumes = append(volumes, accessLogVolume())
				mounts = append(mounts, accessLogVolumeMount(accessPath))
				return volumes, mounts, nil
			}
		}
	}

	return volumes, mounts, nil
}
