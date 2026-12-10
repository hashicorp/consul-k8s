// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package endpoints

import (
	"context"
	"fmt"
	"net"

	"github.com/hashicorp/consul/api"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	consulv1 "github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/common"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
)

// ResidentConfig configures registration of pods served by the node-level resident proxy.
type ResidentConfig struct {
	// Enabled turns on resident mesh registration.
	Enabled bool
	// InboundPort is the port the node proxy accepts inbound mesh traffic on, on its own pod IP.
	InboundPort int
	// OutboundPort is the transparent outbound listener port inside each pod netns.
	OutboundPort int
	// NodeProxyNamespace is the namespace of the node proxy pods.
	NodeProxyNamespace string
	ResidentMeshName   string
}

func residentNodeProxyCheckID(proxySvcID string) string {
	return fmt.Sprintf("%s/resident-node-proxy", proxySvcID)
}

// residentPodReady reports whether the CNI plugin has finished setting up the pod for the resident
// mesh. Until then the node proxy cannot bind sockets in the pod network namespace.
func residentPodReady(pod corev1.Pod) bool {
	return pod.Annotations[constants.KeyResidentMeshStatus] == constants.ResidentMeshStatusComplete &&
		pod.Annotations[constants.AnnotationResidentNetNS] != ""
}

// validateResidentServiceAccount applies connect-init's identity check to resident pods: with ACLs
// enabled, a pod may only be registered as the Consul service named after its Kubernetes service
// account. Sidecar pods are checked by connect-init before their own ACL token is used. Resident
// pods have neither, and the node proxy may write every service, so without this check a pod could
// take another service's identity (and leaf certificate) via the connect-service annotation.
func (r *Controller) validateResidentServiceAccount(pod corev1.Pod, serviceEndpoints corev1.Endpoints) error {
	if r.AuthMethod == "" {
		return nil
	}
	svcName := serviceName(pod, serviceEndpoints)
	if pod.Spec.ServiceAccountName != svcName {
		return fmt.Errorf("service account name %q doesn't match Consul service name %q", pod.Spec.ServiceAccountName, svcName)
	}
	return nil
}

// registerResidentServicesAndHealthCheck registers the service and its proxy for a pod served by the
// node-level resident proxy. The service registration is identical to sidecar mode; the proxy
// registration points at the node proxy's inbound listener on the node proxy pod's IP.
func (r *Controller) registerResidentServicesAndHealthCheck(ctx context.Context, apiClient *api.Client, pod corev1.Pod, podIP string, serviceEndpoints corev1.Endpoints, healthStatus string, desired map[residentWorkloadRegistration]map[string]bool) error {
	if pod.Labels[constants.KeyManagedBy] != constants.ManagedByValue {
		return nil
	}

	serviceRegistration, proxyRegistrations, err := r.createResidentServiceRegistrations(ctx, pod, podIP, serviceEndpoints, healthStatus)
	if err != nil {
		return err
	}

	r.Log.Info("registering resident service with Consul", "name", serviceRegistration.Service.Service,
		"id", serviceRegistration.Service.ID, "health", serviceRegistration.Check.Status)
	if _, err = apiClient.Catalog().Register(serviceRegistration, nil); err != nil {
		return err
	}
	if err = assignServiceVirtualIP(r.Context, apiClient, serviceRegistration.Service); err != nil {
		r.Log.Error(err, "failed to add ip to virtual ip table", "name", serviceRegistration.Service.Service)
	}

	ids := make(map[string]bool, len(proxyRegistrations))
	for _, registration := range proxyRegistrations {
		if _, err := apiClient.Catalog().Register(registration, nil); err != nil {
			return err
		}
		ids[registration.Service.ID] = true
	}
	desired[residentRegistrationKey(serviceRegistration.Node, serviceRegistration.Service.Meta)] = ids
	return nil
}

type residentWorkloadRegistration struct {
	node, pod, uid string
}

func residentRegistrationKey(node string, meta map[string]string) residentWorkloadRegistration {
	return residentWorkloadRegistration{node, meta[constants.MetaKeyPodName], meta[constants.MetaKeyPodUID]}
}

func (r *Controller) createResidentServiceRegistrations(ctx context.Context, pod corev1.Pod, podIP string, serviceEndpoints corev1.Endpoints, healthStatus string) (*api.CatalogRegistration, []*api.CatalogRegistration, error) {
	// Build the base registrations with sidecar-only transparent proxy handling (probe exposure,
	// pod tproxy annotations) switched off; the resident equivalents are applied below.
	base := *pod.DeepCopy()
	base.Annotations[constants.KeyTransparentProxy] = "false"
	nodeProxies, err := r.residentNodeProxyPods(ctx, pod.Spec.NodeName)
	if err != nil {
		return nil, nil, err
	}
	hasReadyProxy := false
	for i := range nodeProxies {
		status, _ := residentNodeProxyHealth(pod.Spec.NodeName, &nodeProxies[i])
		hasReadyProxy = hasReadyProxy || status == api.HealthPassing
	}
	if !hasReadyProxy {
		healthStatus = api.HealthCritical
	}
	serviceRegistration, proxyRegistration, err := r.createServiceRegistrations(ctx, base, podIP, serviceEndpoints, healthStatus)
	if err != nil {
		return nil, nil, err
	}
	if !hasReadyProxy && serviceRegistration.Check != nil {
		serviceRegistration.Check.Output = fmt.Sprintf("no resident node proxy is ready on node %s", pod.Spec.NodeName)
	}

	proxy := proxyRegistration.Service
	proxy.Port = r.Resident.InboundPort
	proxy.Proxy.Mode = api.ProxyModeTransparent
	proxy.Proxy.TransparentProxy = &api.TransparentProxyConfig{OutboundListenerPort: r.Resident.OutboundPort}
	proxy.Proxy.Expose = api.ExposeConfig{}

	// The service and proxy registrations share one meta map; resident keys belong to the proxy only.
	meta := make(map[string]string, len(proxy.Meta)+4)
	for k, v := range proxy.Meta {
		meta[k] = v
	}
	meta[constants.MetaKeyResidentMesh] = "true"
	meta[constants.MetaKeyResidentNode] = pod.Spec.NodeName
	meta[constants.MetaKeyResidentNetNS] = pod.Annotations[constants.AnnotationResidentNetNS]
	meta[constants.MetaKeyResidentPodIP] = podIP
	meta[constants.MetaKeyResidentWorkload] = string(pod.UID)
	proxy.Meta = meta

	// Multiport registrations carry Port 0; like sidecars, the virtual address uses the default port.
	defaultPort := serviceRegistration.Service.Port
	for _, sp := range serviceRegistration.Service.Ports {
		if sp.Default {
			defaultPort = sp.Port
		}
	}
	taggedAddresses, err := r.residentVirtualTaggedAddresses(ctx, pod, serviceEndpoints, defaultPort)
	if err != nil {
		return nil, nil, err
	}
	if taggedAddresses != nil {
		serviceRegistration.Service.TaggedAddresses = taggedAddresses
		proxy.TaggedAddresses = taggedAddresses
	}

	var registrations []*api.CatalogRegistration
	for i := range nodeProxies {
		nodeProxy := &nodeProxies[i]
		if nodeProxy.Status.PodIP == "" {
			continue
		}
		replica := *proxy
		replica.Address = nodeProxy.Status.PodIP
		replica.Meta = make(map[string]string, len(meta)+2)
		for key, value := range meta {
			replica.Meta[key] = value
		}
		replica.Meta[constants.MetaKeyResidentNodeProxyPod] = nodeProxy.Name
		slot := nodeProxy.Labels[constants.LabelResidentMeshSlot]
		revision := nodeProxy.Labels[constants.LabelResidentMeshRevision]
		if slot == "" || revision == "" {
			return nil, nil, fmt.Errorf("resident mesh pod %s/%s is missing its slot or revision label", nodeProxy.Namespace, nodeProxy.Name)
		}
		replica.ID += "~" + slot + "-" + revision
		replica.Meta[constants.MetaKeyResidentReplica] = slot
		check := *proxyRegistration.Check
		check.ServiceID = replica.ID
		check.CheckID = consulHealthCheckID(pod.Namespace, replica.ID)
		status, output := residentNodeProxyHealth(pod.Spec.NodeName, nodeProxy)
		registration := *proxyRegistration
		registration.Service = &replica
		registration.Check = &check
		registration.Checks = api.HealthChecks{{
			CheckID: residentNodeProxyCheckID(replica.ID), Name: constants.ResidentNodeProxyCheckName,
			Type: constants.ConsulKubernetesCheckType, Status: status, ServiceID: replica.ID,
			Output: output, Namespace: replica.Namespace,
		}}
		registrations = append(registrations, &registration)
	}
	return serviceRegistration, registrations, nil
}

// residentVirtualTaggedAddresses mirrors the sidecar transparent proxy behaviour: the Kubernetes
// ClusterIP is registered as the "virtual" tagged address so that upstreams can dial it.
func (r *Controller) residentVirtualTaggedAddresses(ctx context.Context, pod corev1.Pod, serviceEndpoints corev1.Endpoints, consulServicePort int) (map[string]api.ServiceAddress, error) {
	var k8sService corev1.Service
	if err := r.Client.Get(ctx, types.NamespacedName{Name: serviceEndpoints.Name, Namespace: serviceEndpoints.Namespace}, &k8sService); err != nil {
		return nil, err
	}
	if net.ParseIP(k8sService.Spec.ClusterIP) == nil {
		r.Log.Info("skipping syncing service cluster IP to Consul", "name", k8sService.Name, "ns", k8sService.Namespace, "ip", k8sService.Spec.ClusterIP)
		return nil, nil
	}

	var k8sServicePort int32
	for _, sp := range k8sService.Spec.Ports {
		targetPortValue, err := portValueFromIntOrString(pod, sp.TargetPort)
		if err != nil {
			return nil, err
		}
		if (targetPortValue != 0 && targetPortValue == consulServicePort) || sp.Port == int32(consulServicePort) {
			k8sServicePort = sp.Port
			break
		}
	}
	return map[string]api.ServiceAddress{
		clusterIPTaggedAddressName: {Address: k8sService.Spec.ClusterIP, Port: int(k8sServicePort)},
	}, nil
}

// residentNodeProxyHealth returns the health of the node proxy pod running on nodeName.
func residentNodeProxyHealth(nodeName string, pod *corev1.Pod) (string, string) {
	if pod.DeletionTimestamp != nil || pod.Status.PodIP == "" || pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
		return api.HealthCritical, fmt.Sprintf("resident node proxy %s/%s is not serving on node %s", pod.Namespace, pod.Name, nodeName)
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
			return api.HealthPassing, fmt.Sprintf("resident node proxy %s/%s is ready", pod.Namespace, pod.Name)
		}
	}
	return api.HealthCritical, fmt.Sprintf("resident node proxy %s/%s is not ready", pod.Namespace, pod.Name)
}

func (r *Controller) residentNodeProxyPods(ctx context.Context, nodeName string) ([]corev1.Pod, error) {
	if r.Resident.ResidentMeshName == "" || r.Resident.NodeProxyNamespace == "" {
		return nil, fmt.Errorf("resident registration requires a ResidentMesh name and namespace")
	}
	var pods corev1.PodList
	if err := r.Client.List(ctx, &pods, client.InNamespace(r.Resident.NodeProxyNamespace),
		client.MatchingLabels{constants.LabelResidentMeshName: r.Resident.ResidentMeshName}); err != nil {
		return nil, err
	}
	var proxies []corev1.Pod
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Spec.NodeName != nodeName || !r.matchesResidentNodeProxy(pod) {
			continue
		}
		proxies = append(proxies, *pod)
	}
	return proxies, nil
}

func (r *Controller) matchesResidentNodeProxy(pod *corev1.Pod) bool {
	name := pod.Labels[constants.LabelResidentMeshName]
	if pod.Namespace != r.Resident.NodeProxyNamespace || name == "" || name != r.Resident.ResidentMeshName {
		return false
	}
	owner := metav1.GetControllerOf(pod)
	return owner != nil && owner.Name == name && owner.Kind == consulv1.ResidentMeshKind &&
		owner.APIVersion == consulv1.GroupVersion.String()
}

// requestsForResidentNodeProxyPod re-reconciles every service with resident pods on the node of a
// node proxy pod, so the "Resident Node Proxy" check follows the node proxy's readiness.
func (r *Controller) requestsForResidentNodeProxyPod(ctx context.Context, obj client.Object) []reconcile.Request {
	nodeProxy, ok := obj.(*corev1.Pod)
	if !ok || !r.Resident.Enabled || !r.matchesResidentNodeProxy(nodeProxy) || nodeProxy.Spec.NodeName == "" {
		return nil
	}

	var residentPods corev1.PodList
	if err := r.Client.List(ctx, &residentPods, client.MatchingLabels{
		constants.KeyResidentMesh: constants.LabelResidentMeshEnabled,
	}); err != nil {
		r.Log.Error(err, "failed to list resident pods", "node", nodeProxy.Spec.NodeName)
		return nil
	}

	seen := map[types.NamespacedName]bool{}
	var requests []reconcile.Request
	for i := range residentPods.Items {
		pod := &residentPods.Items[i]
		if pod.Spec.NodeName != nodeProxy.Spec.NodeName {
			continue
		}
		for _, req := range r.requestsForPodServices(ctx, pod) {
			if !seen[req.NamespacedName] {
				seen[req.NamespacedName] = true
				requests = append(requests, req)
			}
		}
	}
	return requests
}

// requestsForResidentPod re-reconciles the services of an resident pod when the CNI plugin marks it
// complete, which can happen after its EndpointSlice was last reconciled.
func (r *Controller) requestsForResidentPod(ctx context.Context, obj client.Object) []reconcile.Request {
	pod, ok := obj.(*corev1.Pod)
	if !ok || !r.Resident.Enabled || !common.IsResidentPod(*pod) || !residentPodReady(*pod) {
		return nil
	}
	return r.requestsForPodServices(ctx, pod)
}
