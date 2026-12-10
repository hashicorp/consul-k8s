// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package endpoints

import (
	"context"
	"testing"

	mapset "github.com/deckarep/golang-set"
	logrtest "github.com/go-logr/logr/testr"
	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/sdk/testutil"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	consulv1 "github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
	"github.com/hashicorp/consul-k8s/control-plane/helper/test"
)

const residentNetNS = "/var/run/netns/cni-1234"

func createResidentPod(name, ip, status string) *corev1.Pod {
	pod := createServicePod(name, ip, true, true)
	pod.Labels[constants.KeyResidentMesh] = constants.LabelResidentMeshEnabled
	pod.Annotations[constants.KeyResidentMeshStatus] = status
	if status == constants.ResidentMeshStatusComplete {
		pod.Annotations[constants.AnnotationResidentNetNS] = residentNetNS
	}
	pod.Annotations[constants.AnnotationPort] = "8080"
	pod.Annotations[constants.AnnotationUpstreams] = "backend:1234"
	return pod
}

const (
	residentNodeProxyIP = "10.244.1.9"
	residentMeshName    = "resident"
	firstProxyID        = "pod1-web-sidecar-proxy~0-1234567890"
)

func createResidentNodeProxyPod(node string, ready bool) *corev1.Pod {
	status := corev1.ConditionFalse
	podIP := ""
	if ready {
		status = corev1.ConditionTrue
		podIP = residentNodeProxyIP
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "consul-resident-mesh-" + node,
			Namespace: "consul",
			Labels: map[string]string{
				constants.LabelResidentMeshName:     residentMeshName,
				constants.LabelResidentMeshSlot:     "0",
				constants.LabelResidentMeshRevision: "1234567890",
			},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(
				&metav1.ObjectMeta{Name: residentMeshName, UID: "resident-uid"},
				consulv1.GroupVersion.WithKind(consulv1.ResidentMeshKind),
			)},
		},
		Spec:   corev1.PodSpec{NodeName: node},
		Status: corev1.PodStatus{PodIP: podIP, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}}},
	}
}

func residentTestObjects(podStatus string, nodeProxyReady bool) []runtime.Object {
	ready := true
	pod := createResidentPod("pod1", "1.2.3.4", podStatus)
	slice := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "web",
			Namespace: "default",
			Labels:    map[string]string{discoveryv1.LabelServiceName: "web"},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
		Endpoints: []discoveryv1.Endpoint{{
			Addresses:  []string{"1.2.3.4"},
			Conditions: discoveryv1.EndpointConditions{Ready: &ready},
			TargetRef:  &corev1.ObjectReference{Kind: "Pod", Name: "pod1", Namespace: "default"},
		}},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.20",
			Ports:     []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt(8080)}},
		},
	}
	return []runtime.Object{
		pod, slice, svc,
		createResidentNodeProxyPod(nodeName, nodeProxyReady),
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}},
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
	}
}

func TestReconcile_ResidentPod(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		podStatus        string
		nodeProxyReady   bool
		expectRegistered bool
		expectProxyCheck string
		expectProxyAddr  string
		// nodeProxyLosesIP re-reconciles after the node proxy pod loses its IP.
		nodeProxyLosesIP bool
		expectNoProxy    bool
	}{
		"registers once CNI is complete": {
			podStatus:        constants.ResidentMeshStatusComplete,
			nodeProxyReady:   true,
			expectRegistered: true,
			expectProxyCheck: api.HealthPassing,
			expectProxyAddr:  residentNodeProxyIP,
		},
		"proxy is not registered at the app pod IP while the node proxy has no IP": {
			podStatus:        constants.ResidentMeshStatusComplete,
			nodeProxyReady:   false,
			expectRegistered: true,
			expectNoProxy:    true,
		},
		"proxy is deregistered when the node proxy loses its IP": {
			podStatus:        constants.ResidentMeshStatusComplete,
			nodeProxyReady:   true,
			nodeProxyLosesIP: true,
			expectRegistered: true,
			expectNoProxy:    true,
		},
		"waits for CNI": {
			podStatus:      constants.ResidentMeshStatusWaiting,
			nodeProxyReady: true,
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fakeClient := fake.NewClientBuilder().
				WithScheme(endpointSliceTestScheme(t)).
				WithRuntimeObjects(residentTestObjects(c.podStatus, c.nodeProxyReady)...).
				Build()
			testClient := test.TestServerWithMockConnMgrWatcher(t, nil)
			consulClient := testClient.APIClient

			ep := &Controller{
				Client:                fakeClient,
				Log:                   logrtest.New(t),
				ConsulClientConfig:    testClient.Cfg,
				ConsulServerConnMgr:   testClient.Watcher,
				AllowK8sNamespacesSet: mapset.NewSetWith("*"),
				DenyK8sNamespacesSet:  mapset.NewSetWith(),
				ReleaseName:           "consul",
				ReleaseNamespace:      "consul",
				// Sidecar tproxy settings must not leak into resident registrations.
				EnableTransparentProxy: true,
				TProxyOverwriteProbes:  true,
				Resident: ResidentConfig{
					Enabled:            true,
					InboundPort:        15006,
					OutboundPort:       15001,
					NodeProxyNamespace: "consul",
					ResidentMeshName:   residentMeshName,
				},
			}

			req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "default", Name: "web"}}
			resp, err := ep.Reconcile(context.Background(), req)
			require.NoError(t, err)

			if c.nodeProxyLosesIP {
				proxies, _, err := consulClient.Catalog().Service("web-sidecar-proxy", "", nil)
				require.NoError(t, err)
				require.Len(t, proxies, 1)
				var nodeProxy corev1.Pod
				require.NoError(t, fakeClient.Get(context.Background(),
					types.NamespacedName{Namespace: "consul", Name: "consul-resident-mesh-" + nodeName}, &nodeProxy))
				nodeProxy.Status = createResidentNodeProxyPod(nodeName, false).Status
				require.NoError(t, fakeClient.Status().Update(context.Background(), &nodeProxy))
				resp, err = ep.Reconcile(context.Background(), req)
				require.NoError(t, err)
			}

			proxies, _, err := consulClient.Catalog().Service("web-sidecar-proxy", "", nil)
			require.NoError(t, err)
			if !c.expectRegistered {
				require.Empty(t, proxies)
				require.NotZero(t, resp.RequeueAfter, "pods waiting for CNI must be retried")
				return
			}

			services, _, err := consulClient.Catalog().Service("web", "", nil)
			require.NoError(t, err)
			require.Len(t, services, 1)
			require.Equal(t, consulNodeName, services[0].Node)
			require.Equal(t, 8080, services[0].ServicePort)
			require.NotContains(t, services[0].ServiceMeta, constants.MetaKeyResidentMesh)
			require.Equal(t, api.ServiceAddress{Address: "10.96.0.20", Port: 80}, services[0].ServiceTaggedAddresses["virtual"])

			if c.expectNoProxy {
				require.Empty(t, proxies, "the proxy must never be registered at the app pod IP")
				return
			}
			require.Len(t, proxies, 1)
			proxy := proxies[0]
			require.Equal(t, consulNodeName, proxy.Node)
			require.Equal(t, firstProxyID, proxy.ServiceID)
			require.Equal(t, c.expectProxyAddr, proxy.ServiceAddress)
			require.Equal(t, 15006, proxy.ServicePort)
			require.Equal(t, "true", proxy.ServiceMeta[constants.MetaKeyResidentMesh])
			require.Equal(t, nodeName, proxy.ServiceMeta[constants.MetaKeyResidentNode])
			require.Equal(t, residentNetNS, proxy.ServiceMeta[constants.MetaKeyResidentNetNS])
			require.Equal(t, "1.2.3.4", proxy.ServiceMeta[constants.MetaKeyResidentPodIP])
			require.Equal(t, api.ServiceAddress{Address: "10.96.0.20", Port: 80}, proxy.ServiceTaggedAddresses["virtual"])
			require.Equal(t, api.ProxyModeTransparent, proxy.ServiceProxy.Mode)
			require.Equal(t, 15001, proxy.ServiceProxy.TransparentProxy.OutboundListenerPort)
			require.Equal(t, "web", proxy.ServiceProxy.DestinationServiceName)
			require.Equal(t, 8080, proxy.ServiceProxy.LocalServicePort)
			require.Empty(t, proxy.ServiceProxy.Expose.Paths)
			require.Len(t, proxy.ServiceProxy.Upstreams, 1)
			require.Equal(t, "backend", proxy.ServiceProxy.Upstreams[0].DestinationName)

			checks, _, err := consulClient.Health().Checks("web-sidecar-proxy", nil)
			require.NoError(t, err)
			var nodeProxyCheck *api.HealthCheck
			for _, chk := range checks {
				if chk.Name == constants.ResidentNodeProxyCheckName {
					nodeProxyCheck = chk
				}
			}
			require.NotNil(t, nodeProxyCheck)
			require.Equal(t, firstProxyID+"/resident-node-proxy", nodeProxyCheck.CheckID)
			require.Equal(t, c.expectProxyCheck, nodeProxyCheck.Status)
		})
	}
}

func TestReconcile_ResidentReplicaLoss(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	objects := residentTestObjects(constants.ResidentMeshStatusComplete, true)
	first := objects[3].(*corev1.Pod)
	second := first.DeepCopy()
	second.Name += "-second"
	second.Labels[constants.LabelResidentMeshSlot] = "1"
	second.Status.PodIP = "10.244.1.10"
	fakeClient := fake.NewClientBuilder().WithScheme(endpointSliceTestScheme(t)).
		WithRuntimeObjects(append(objects, second)...).Build()
	testClient := test.TestServerWithMockConnMgrWatcher(t, nil)
	r := &Controller{
		Client:                fakeClient,
		Log:                   logrtest.New(t),
		ConsulClientConfig:    testClient.Cfg,
		ConsulServerConnMgr:   testClient.Watcher,
		AllowK8sNamespacesSet: mapset.NewSetWith("*"),
		DenyK8sNamespacesSet:  mapset.NewSetWith(),
		ReleaseName:           "consul",
		ReleaseNamespace:      "consul",
		Resident: ResidentConfig{
			Enabled:            true,
			InboundPort:        15006,
			OutboundPort:       15001,
			NodeProxyNamespace: "consul",
			ResidentMeshName:   residentMeshName,
		},
	}
	reconcile := func() {
		t.Helper()
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "default", Name: "web"}})
		require.NoError(t, err)
	}
	passing := func(service string) []string {
		t.Helper()
		entries, _, err := testClient.APIClient.Health().Service(service, "", true, nil)
		require.NoError(t, err)
		ids := make([]string, 0, len(entries))
		for _, entry := range entries {
			ids = append(ids, entry.Service.ID)
		}
		return ids
	}
	const secondID = "pod1-web-sidecar-proxy~1-1234567890"
	reconcile()
	require.ElementsMatch(t, []string{firstProxyID, secondID}, passing("web-sidecar-proxy"))

	require.NoError(t, fakeClient.Get(ctx, client.ObjectKeyFromObject(first), first))
	first.Status.Conditions[0].Status = corev1.ConditionFalse
	require.NoError(t, fakeClient.Status().Update(ctx, first))
	reconcile()
	require.Equal(t, []string{secondID}, passing("web-sidecar-proxy"))
	require.Equal(t, []string{"pod1-web"}, passing("web"))

	require.NoError(t, fakeClient.Delete(ctx, first))
	reconcile()
	proxies, _, err := testClient.APIClient.Catalog().Service("web-sidecar-proxy", "", nil)
	require.NoError(t, err)
	require.Len(t, proxies, 1)
	require.Equal(t, secondID, proxies[0].ServiceID)
	require.Equal(t, second.Status.PodIP, proxies[0].ServiceAddress)
	require.Equal(t, []string{"pod1-web"}, passing("web"))
}

func TestReconcile_ResidentPodServiceAccount(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		serviceAccount    string
		alreadyRegistered bool
		expectRegistered  bool
	}{
		"matching service account is registered": {
			serviceAccount:   "web",
			expectRegistered: true,
		},
		"mismatched service account is not registered": {
			serviceAccount: "other",
		},
		"mismatched service account removes an existing registration": {
			serviceAccount:    "other",
			alreadyRegistered: true,
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			objs := residentTestObjects(constants.ResidentMeshStatusComplete, true)
			objs[0].(*corev1.Pod).Spec.ServiceAccountName = c.serviceAccount
			fakeClient := fake.NewClientBuilder().WithScheme(endpointSliceTestScheme(t)).WithRuntimeObjects(objs...).Build()
			testClient := test.TestServerWithMockConnMgrWatcher(t, func(cfg *testutil.TestServerConfig) {
				cfg.ACL.Enabled = true
				cfg.ACL.Tokens.InitialManagement = "123e4567-e89b-12d3-a456-426614174000"
			})
			testClient.TestServer.WaitForActiveCARoot(t)

			ep := &Controller{
				Client:                fakeClient,
				Log:                   logrtest.New(t),
				ConsulClientConfig:    testClient.Cfg,
				ConsulServerConnMgr:   testClient.Watcher,
				AllowK8sNamespacesSet: mapset.NewSetWith("*"),
				DenyK8sNamespacesSet:  mapset.NewSetWith(),
				ReleaseName:           "consul",
				ReleaseNamespace:      "consul",
				Resident: ResidentConfig{
					Enabled:            true,
					InboundPort:        15006,
					OutboundPort:       15001,
					NodeProxyNamespace: "consul",
					ResidentMeshName:   residentMeshName,
				},
			}
			req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "default", Name: "web"}}
			registered := func() int {
				proxies, _, err := testClient.APIClient.Catalog().Service("web-sidecar-proxy", "", nil)
				require.NoError(t, err)
				services, _, err := testClient.APIClient.Catalog().Service("web", "", nil)
				require.NoError(t, err)
				require.Equal(t, len(services), len(proxies))
				return len(proxies)
			}

			if c.alreadyRegistered {
				// Registered before the check applied (ACL login disabled).
				_, err := ep.Reconcile(context.Background(), req)
				require.NoError(t, err)
				require.Equal(t, 1, registered())
			}

			ep.AuthMethod = test.AuthMethod
			resp, err := ep.Reconcile(context.Background(), req)
			require.NoError(t, err)
			require.Zero(t, resp.RequeueAfter, "a service account mismatch must not be retried")
			if c.expectRegistered {
				require.Equal(t, 1, registered())
			} else {
				require.Zero(t, registered())
			}
		})
	}
}

func TestRequestsForResidentNodeProxyPod(t *testing.T) {
	t.Parallel()

	objs := residentTestObjects(constants.ResidentMeshStatusComplete, true)
	otherNode := createResidentPod("pod2", "1.2.3.5", constants.ResidentMeshStatusComplete)
	otherNode.Spec.NodeName = "other-node"
	objs = append(objs, otherNode)
	fakeClient := fake.NewClientBuilder().WithScheme(endpointSliceTestScheme(t)).WithRuntimeObjects(objs...).Build()

	ep := &Controller{
		Client: fakeClient,
		Log:    logrtest.New(t),
		Resident: ResidentConfig{
			Enabled:            true,
			NodeProxyNamespace: "consul",
			ResidentMeshName:   residentMeshName,
		},
	}

	reqs := ep.requestsForResidentNodeProxyPod(context.Background(), createResidentNodeProxyPod(nodeName, false))
	require.Len(t, reqs, 1)
	require.Equal(t, types.NamespacedName{Namespace: "default", Name: "web"}, reqs[0].NamespacedName)

	unowned := createResidentNodeProxyPod(nodeName, true)
	unowned.OwnerReferences = nil
	require.Empty(t, ep.requestsForResidentNodeProxyPod(context.Background(), unowned),
		"matching labels alone do not make a pod a ResidentMesh replica")
}

func TestCreateResidentServiceRegistrations_NativeMultiport(t *testing.T) {
	t.Parallel()
	objects := residentTestObjects(constants.ResidentMeshStatusComplete, true)
	pod := objects[0].(*corev1.Pod)
	pod.Spec.Containers = []corev1.Container{{Name: "app", Ports: []corev1.ContainerPort{
		{Name: "http", ContainerPort: 8080},
		{Name: "admin", ContainerPort: 9090},
	}}}
	pod.Annotations[constants.AnnotationPort] = "http,admin"
	objects[2].(*corev1.Service).Spec.Ports = []corev1.ServicePort{
		{Name: "admin", Port: 90, TargetPort: intstr.FromString("admin")},
		{Name: "http", Port: 80, TargetPort: intstr.FromString("http")},
	}
	endpoints := corev1.Endpoints{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
		Subsets: []corev1.EndpointSubset{{Ports: []corev1.EndpointPort{
			{Name: "http", Port: 8080},
			{Name: "admin", Port: 9090},
		}}},
	}
	r := &Controller{
		Client:                   fake.NewClientBuilder().WithScheme(endpointSliceTestScheme(t)).WithRuntimeObjects(objects...).Build(),
		Log:                      logrtest.New(t),
		IsEnterpriseDistribution: true,
		Resident: ResidentConfig{
			Enabled:            true,
			InboundPort:        15006,
			OutboundPort:       15001,
			NodeProxyNamespace: "consul",
			ResidentMeshName:   residentMeshName,
		},
	}

	service, proxies, err := r.createResidentServiceRegistrations(context.Background(), *pod, "1.2.3.4", endpoints, api.HealthPassing)
	require.NoError(t, err)
	ports := api.ServicePorts{{Name: "http", Port: 8080, Default: true}, {Name: "admin", Port: 9090}}
	require.Equal(t, ports, service.Service.Ports)
	require.Zero(t, service.Service.Port)
	// The ClusterIP is registered with the Kubernetes port of the default Consul port, as for sidecars.
	virtual := api.ServiceAddress{Address: "10.96.0.20", Port: 80}
	require.Equal(t, virtual, service.Service.TaggedAddresses["virtual"])

	require.Len(t, proxies, 1)
	proxy := proxies[0].Service
	require.Equal(t, ports, proxy.Ports)
	require.Equal(t, 15006, proxy.Port, "every port is served by the node proxy's inbound listener")
	require.Equal(t, residentNodeProxyIP, proxy.Address)
	require.Zero(t, proxy.Proxy.LocalServicePort)
	require.Equal(t, virtual, proxy.TaggedAddresses["virtual"])
}
