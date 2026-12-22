// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package controllers

import (
	"context"
	"testing"

	mapset "github.com/deckarep/golang-set"

	"github.com/hashicorp/consul-k8s/control-plane/api-gateway/common"
	"github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"

	"github.com/stretchr/testify/require"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gwv1 "sigs.k8s.io/gateway-api/apis/v1"
)

func TestTransformEndpoints(t *testing.T) {
	t.Parallel()

	httpRoute := &gwv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "http",
			Namespace: "test",
		},
		Spec: gwv1.HTTPRouteSpec{
			Rules: []gwv1.HTTPRouteRule{
				{BackendRefs: []gwv1.HTTPBackendRef{
					{BackendRef: gwv1.BackendRef{
						BackendObjectReference: gwv1.BackendObjectReference{Name: "http-test-namespace"},
					}},
					{BackendRef: gwv1.BackendRef{
						BackendObjectReference: gwv1.BackendObjectReference{Name: "http-other-namespace", Namespace: common.PointerTo(gwv1.Namespace("other"))},
					}},
					{BackendRef: gwv1.BackendRef{
						BackendObjectReference: gwv1.BackendObjectReference{Name: "http-system-namespace", Namespace: common.PointerTo(gwv1.Namespace("system"))},
					}},
					{BackendRef: gwv1.BackendRef{
						BackendObjectReference: gwv1.BackendObjectReference{Name: "http-public-namespace", Namespace: common.PointerTo(gwv1.Namespace("public"))},
					}},
					{BackendRef: gwv1.BackendRef{
						BackendObjectReference: gwv1.BackendObjectReference{Name: "http-local-path-storage-namespace", Namespace: common.PointerTo(gwv1.Namespace("local-path-storage"))},
					}}},
				},
			},
			CommonRouteSpec: gwv1.CommonRouteSpec{
				ParentRefs: []gwv1.ParentReference{
					{Name: "http-gateway"},
					{Name: "general-gateway"},
				},
			},
		},
	}
	tcpRoute := &gwv1.TCPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tcp",
			Namespace: "test",
		},
		Spec: gwv1.TCPRouteSpec{
			Rules: []gwv1.TCPRouteRule{
				{BackendRefs: []gwv1.BackendRef{
					{BackendObjectReference: gwv1.BackendObjectReference{Name: "tcp-test-namespace"}},
					{BackendObjectReference: gwv1.BackendObjectReference{Name: "tcp-other-namespace", Namespace: common.PointerTo(gwv1.Namespace("other"))}},
					{BackendObjectReference: gwv1.BackendObjectReference{Name: "tcp-system-namespace", Namespace: common.PointerTo(gwv1.Namespace("system"))}},
					{BackendObjectReference: gwv1.BackendObjectReference{Name: "tcp-public-namespace", Namespace: common.PointerTo(gwv1.Namespace("public"))}},
					{BackendObjectReference: gwv1.BackendObjectReference{Name: "tcp-local-path-storage-namespace", Namespace: common.PointerTo(gwv1.Namespace("local-path-storage"))}},
				}},
			},
			CommonRouteSpec: gwv1.CommonRouteSpec{
				ParentRefs: []gwv1.ParentReference{
					{Name: "tcp-gateway"},
					{Name: "general-gateway"},
				},
			},
		},
	}

	for name, tt := range map[string]struct {
		endpoints         *corev1.Endpoints
		expected          []reconcile.Request
		allowedNamespaces []string
		denyNamespaces    []string
	}{
		"ignore system namespace": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-system-namespace",
					Namespace: metav1.NamespaceSystem,
				},
			},
			allowedNamespaces: []string{"*"},
		},
		"ignore public namespace": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-public-namespace",
					Namespace: metav1.NamespacePublic,
				},
			},
			allowedNamespaces: []string{"*"},
		},
		"ignore local-path-storage namespace": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-local-path-storage-namespace",
					Namespace: "local-path-storage",
				},
			},
			allowedNamespaces: []string{"*"},
		},
		"explicit deny namespace": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-test-namespace",
					Namespace: "test",
				},
			},
			allowedNamespaces: []string{"*"},
			denyNamespaces:    []string{"test"},
		},
		"ignore labels": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-test-namespace",
					Namespace: "test",
					Labels: map[string]string{
						constants.LabelServiceIgnore: "true",
					},
				},
			},
			allowedNamespaces: []string{"test"},
		},
		"http same namespace wildcard allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-test-namespace",
					Namespace: "test",
				},
			},
			allowedNamespaces: []string{"*"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "http-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
		"http same namespace explicit allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-test-namespace",
					Namespace: "test",
				},
			},
			allowedNamespaces: []string{"test"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "http-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
		"http other namespace wildcard allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-other-namespace",
					Namespace: "other",
				},
			},
			allowedNamespaces: []string{"*"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "http-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
		"http other namespace explicit allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "http-other-namespace",
					Namespace: "other",
				},
			},
			allowedNamespaces: []string{"other"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "http-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
		"tcp same namespace wildcard allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "tcp-test-namespace",
					Namespace: "test",
				},
			},
			allowedNamespaces: []string{"*"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "tcp-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
		"tcp same namespace explicit allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "tcp-test-namespace",
					Namespace: "test",
				},
			},
			allowedNamespaces: []string{"test"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "tcp-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
		"tcp other namespace wildcard allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "tcp-other-namespace",
					Namespace: "other",
				},
			},
			allowedNamespaces: []string{"*"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "tcp-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
		"tcp other namespace explicit allow": {
			endpoints: &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "tcp-other-namespace",
					Namespace: "other",
				},
			},
			allowedNamespaces: []string{"other"},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "tcp-gateway", Namespace: "test"}},
				{NamespacedName: types.NamespacedName{Name: "general-gateway", Namespace: "test"}},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := runtime.NewScheme()
			require.NoError(t, clientgoscheme.AddToScheme(s))
			require.NoError(t, gwv1.Install(s))
			require.NoError(t, gwv1.Install(s))
			require.NoError(t, gwv1.Install(s))
			require.NoError(t, v1alpha1.AddToScheme(s))

			denySet := mapset.NewSet()
			for _, v := range tt.denyNamespaces {
				denySet.Add(v)
			}
			allowSet := mapset.NewSet()
			for _, v := range tt.allowedNamespaces {
				allowSet.Add(v)
			}

			fakeClient := registerFieldIndexersForTest(fake.NewClientBuilder().WithScheme(s).WithRuntimeObjects(httpRoute, tcpRoute)).Build()

			controller := GatewayController{
				Client:                fakeClient,
				ApiReader:             fakeClient,
				denyK8sNamespacesSet:  denySet,
				allowK8sNamespacesSet: allowSet,
				supportsTCPRoute:      true,
			}

			require.ElementsMatch(t, tt.expected, controller.transformEndpoints(context.Background(), tt.endpoints))
		})
	}
}

func TestTransformHPA(t *testing.T) {
	t.Parallel()

	controller := GatewayController{}

	for name, tt := range map[string]struct {
		hpa      *autoscalingv2.HorizontalPodAutoscaler
		expected []reconcile.Request
	}{
		"deployment target enqueues gateway deployment name": {
			hpa: &autoscalingv2.HorizontalPodAutoscaler{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "api-gateway-hpa",
					Namespace: "default",
				},
				Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
					ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
						Kind: "Deployment",
						Name: "api-gateway",
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "api-gateway", Namespace: "default"}},
			},
		},
		"non deployment target is ignored": {
			hpa: &autoscalingv2.HorizontalPodAutoscaler{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "service-hpa",
					Namespace: "default",
				},
				Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
					ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
						Kind: "StatefulSet",
						Name: "api-gateway",
					},
				},
			},
		},
		"empty deployment target name is ignored": {
			hpa: &autoscalingv2.HorizontalPodAutoscaler{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "api-gateway-hpa",
					Namespace: "default",
				},
				Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
					ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
						Kind: "Deployment",
					},
				},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.ElementsMatch(t, tt.expected, controller.transformHPA(context.Background(), tt.hpa))
		})
	}
}

func TestTransformHTTPRoute(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		route    *gwv1.HTTPRoute
		expected []reconcile.Request
	}{
		"route with parent empty namespace": {
			route: &gwv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.HTTPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway"},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "default"}},
			},
		},
		"route with parent with namespace": {
			route: &gwv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.HTTPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway", Namespace: common.PointerTo(gwv1.Namespace("other"))},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "other"}},
			},
		},
		"route with non gateway parent with namespace": {
			route: &gwv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.HTTPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway", Group: common.PointerTo(gwv1.Group("group"))},
						},
					},
				},
			},
			expected: []reconcile.Request{},
		},
		"route with parent in status and no namespace": {
			route: &gwv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Status: gwv1.HTTPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway"}},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "default"}},
			},
		},
		"route with parent in status and namespace": {
			route: &gwv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Status: gwv1.HTTPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway", Namespace: common.PointerTo(gwv1.Namespace("other"))}},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "other"}},
			},
		},
		"route with non gateway parent in status": {
			route: &gwv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Status: gwv1.HTTPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway", Group: common.PointerTo(gwv1.Group("group"))}},
						},
					},
				},
			},
			expected: []reconcile.Request{},
		},
		"route parent in spec and in status": {
			route: &gwv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.HTTPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway-one"},
						},
					},
				},
				Status: gwv1.HTTPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway-two"}},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway-one", Namespace: "default"}},
				{NamespacedName: types.NamespacedName{Name: "gateway-two", Namespace: "default"}},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			controller := GatewayController{}

			require.ElementsMatch(t, tt.expected, controller.transformHTTPRoute(context.Background(), tt.route))
		})
	}
}

func TestTransformTCPRoute(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		route    *gwv1.TCPRoute
		expected []reconcile.Request
	}{
		"route with parent empty namespace": {
			route: &gwv1.TCPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.TCPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway"},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "default"}},
			},
		},
		"route with parent with namespace": {
			route: &gwv1.TCPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.TCPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway", Namespace: common.PointerTo(gwv1.Namespace("other"))},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "other"}},
			},
		},
		"route with non gateway parent with namespace": {
			route: &gwv1.TCPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.TCPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway", Group: common.PointerTo(gwv1.Group("group"))},
						},
					},
				},
			},
			expected: []reconcile.Request{},
		},
		"route with parent in status and no namespace": {
			route: &gwv1.TCPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Status: gwv1.TCPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway"}},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "default"}},
			},
		},
		"route with parent in status and namespace": {
			route: &gwv1.TCPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Status: gwv1.TCPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway", Namespace: common.PointerTo(gwv1.Namespace("other"))}},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "other"}},
			},
		},
		"route with non gateway parent in status": {
			route: &gwv1.TCPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Status: gwv1.TCPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway", Group: common.PointerTo(gwv1.Group("group"))}},
						},
					},
				},
			},
			expected: []reconcile.Request{},
		},
		"route parent in spec and in status": {
			route: &gwv1.TCPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
				},
				Spec: gwv1.TCPRouteSpec{
					CommonRouteSpec: gwv1.CommonRouteSpec{
						ParentRefs: []gwv1.ParentReference{
							{Name: "gateway-one"},
						},
					},
				},
				Status: gwv1.TCPRouteStatus{
					RouteStatus: gwv1.RouteStatus{
						Parents: []gwv1.RouteParentStatus{
							{ParentRef: gwv1.ParentReference{Name: "gateway-two"}},
						},
					},
				},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway-one", Namespace: "default"}},
				{NamespacedName: types.NamespacedName{Name: "gateway-two", Namespace: "default"}},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			controller := GatewayController{
				supportsTCPRoute: true,
			}

			require.ElementsMatch(t, tt.expected, controller.transformTCPRoute(context.Background(), tt.route))
		})
	}
}

func TestTransformSecret(t *testing.T) {
	t.Parallel()

	gateway := &gwv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gateway",
			Namespace: "test",
		},
		Spec: gwv1.GatewaySpec{
			Listeners: []gwv1.Listener{
				{Name: "terminate", TLS: &gwv1.ListenerTLSConfig{
					Mode: common.PointerTo(gwv1.TLSModeTerminate),
					CertificateRefs: []gwv1.SecretObjectReference{
						{Name: "secret-no-namespace"},
						{Name: "secret-namespace", Namespace: common.PointerTo(gwv1.Namespace("other"))},
					},
				}},
				{Name: "passthrough", TLS: &gwv1.ListenerTLSConfig{
					Mode: common.PointerTo(gwv1.TLSModePassthrough),
					CertificateRefs: []gwv1.SecretObjectReference{
						{Name: "passthrough", Namespace: common.PointerTo(gwv1.Namespace("other"))},
					},
				}},
			},
		},
	}

	for name, tt := range map[string]struct {
		secret   *corev1.Secret
		expected []reconcile.Request
	}{
		"explicit namespace from parent": {
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "secret-namespace", Namespace: "other"},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "test"}},
			},
		},
		"implicit namespace from parent": {
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "secret-no-namespace", Namespace: "test"},
			},
			expected: []reconcile.Request{
				{NamespacedName: types.NamespacedName{Name: "gateway", Namespace: "test"}},
			},
		},
		"mismatched namespace": {
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "secret-no-namespace", Namespace: "other"},
			},
		},
		"mismatched names": {
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "something", Namespace: "test"},
			},
		},
		"passthrough ignored": {
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "passthrough", Namespace: "other"},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tt := tt

			t.Parallel()

			s := runtime.NewScheme()
			require.NoError(t, clientgoscheme.AddToScheme(s))
			require.NoError(t, gwv1.Install(s))
			require.NoError(t, gwv1.Install(s))
			require.NoError(t, gwv1.Install(s))
			require.NoError(t, v1alpha1.AddToScheme(s))

			fakeClient := registerFieldIndexersForTest(fake.NewClientBuilder().WithScheme(s)).WithRuntimeObjects(gateway).Build()

			controller := GatewayController{
				Client:           fakeClient,
				ApiReader:        fakeClient,
				supportsTCPRoute: true,
			}

			require.ElementsMatch(t, tt.expected, controller.transformSecret(context.Background(), tt.secret))
		})
	}
}

func TestMergeGatewayClassConfig(t *testing.T) {
	t.Parallel()

	base := &v1alpha1.GatewayClassConfig{
		Spec: v1alpha1.GatewayClassConfigSpec{
			ServiceType:  (*corev1.ServiceType)(common.PointerTo("ClusterIP")),
			NodeSelector: map[string]string{"disk": "ssd", "zone": "us-east-1a"},
			DeploymentSpec: v1alpha1.DeploymentSpec{
				DefaultInstances: common.PointerTo(int32(2)),
			},
			Metrics: v1alpha1.MetricsSpec{
				Port: common.PointerTo(int32(9090)),
			},
		},
	}

	override := &v1alpha1.GatewayClassConfig{
		Spec: v1alpha1.GatewayClassConfigSpec{
			ServiceType:  (*corev1.ServiceType)(common.PointerTo("LoadBalancer")),
			NodeSelector: map[string]string{"zone": "us-east-1b", "role": "gateway"},
			DeploymentSpec: v1alpha1.DeploymentSpec{
				DefaultInstances: common.PointerTo(int32(5)),
			},
			Metrics: v1alpha1.MetricsSpec{
				Port: common.PointerTo(int32(9191)),
			},
		},
	}

	merged := mergeGatewayClassConfig(base, override)
	require.NotNil(t, merged)
	require.Equal(t, corev1.ServiceType("LoadBalancer"), *merged.Spec.ServiceType)
	require.Equal(t, int32(5), *merged.Spec.DeploymentSpec.DefaultInstances)
	require.Equal(t, int32(9191), *merged.Spec.Metrics.Port)
	require.Equal(t, "ssd", merged.Spec.NodeSelector["disk"])
	require.Equal(t, "us-east-1b", merged.Spec.NodeSelector["zone"])
	require.Equal(t, "gateway", merged.Spec.NodeSelector["role"])
}

func TestGetEffectiveGatewayClassConfig(t *testing.T) {
	t.Parallel()

	s := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(s))
	require.NoError(t, gwv1.Install(s))
	require.NoError(t, v1alpha1.AddToScheme(s))

	classConfig := &v1alpha1.GatewayClassConfig{
		ObjectMeta: metav1.ObjectMeta{Name: "default-class-config"},
		Spec: v1alpha1.GatewayClassConfigSpec{
			ServiceType: (*corev1.ServiceType)(common.PointerTo("ClusterIP")),
		},
	}

	gatewayOverrideConfig := &v1alpha1.GatewayClassConfig{
		ObjectMeta: metav1.ObjectMeta{Name: "override-config"},
		Spec: v1alpha1.GatewayClassConfigSpec{
			ServiceType: (*corev1.ServiceType)(common.PointerTo("LoadBalancer")),
		},
	}

	gc := &gwv1.GatewayClass{
		ObjectMeta: metav1.ObjectMeta{Name: "consul"},
		Spec: gwv1.GatewayClassSpec{
			ControllerName: common.GatewayClassControllerName,
			ParametersRef: &gwv1.ParametersReference{
				Group: gwv1.Group(v1alpha1.GroupVersion.Group),
				Kind:  v1alpha1.GatewayClassConfigKind,
				Name:  "default-class-config",
			},
		},
	}

	client := fake.NewClientBuilder().WithScheme(s).WithObjects(classConfig, gatewayOverrideConfig, gc).Build()
	controller := GatewayController{Client: client}

	t.Run("without infrastructure parametersRef returns class config", func(t *testing.T) {
		gw := gwv1.Gateway{
			Spec: gwv1.GatewaySpec{
				GatewayClassName: "consul",
			},
		}

		res, err := controller.getEffectiveGatewayClassConfig(context.Background(), gw, gc)
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, corev1.ServiceType("ClusterIP"), *res.Spec.ServiceType)
	})

	t.Run("with valid infrastructure parametersRef overrides class config", func(t *testing.T) {
		gw := gwv1.Gateway{
			Spec: gwv1.GatewaySpec{
				GatewayClassName: "consul",
				Infrastructure: &gwv1.GatewayInfrastructure{
					ParametersRef: &gwv1.LocalParametersReference{
						Group: gwv1.Group(v1alpha1.GroupVersion.Group),
						Kind:  gwv1.Kind(v1alpha1.GatewayClassConfigKind),
						Name:  "override-config",
					},
				},
			},
		}

		res, err := controller.getEffectiveGatewayClassConfig(context.Background(), gw, gc)
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, corev1.ServiceType("LoadBalancer"), *res.Spec.ServiceType)
	})

	t.Run("with missing infrastructure parametersRef returns error", func(t *testing.T) {
		gw := gwv1.Gateway{
			Spec: gwv1.GatewaySpec{
				GatewayClassName: "consul",
				Infrastructure: &gwv1.GatewayInfrastructure{
					ParametersRef: &gwv1.LocalParametersReference{
						Group: gwv1.Group(v1alpha1.GroupVersion.Group),
						Kind:  gwv1.Kind(v1alpha1.GatewayClassConfigKind),
						Name:  "non-existent-config",
					},
				},
			},
		}

		res, err := controller.getEffectiveGatewayClassConfig(context.Background(), gw, gc)
		require.Error(t, err)
		require.Nil(t, res)
		require.Contains(t, err.Error(), "GatewayClassConfig not found")
	})

	t.Run("with unsupported kind returns error", func(t *testing.T) {
		gw := gwv1.Gateway{
			Spec: gwv1.GatewaySpec{
				GatewayClassName: "consul",
				Infrastructure: &gwv1.GatewayInfrastructure{
					ParametersRef: &gwv1.LocalParametersReference{
						Group: gwv1.Group(v1alpha1.GroupVersion.Group),
						Kind:  "ConfigMap",
						Name:  "my-cm",
					},
				},
			},
		}

		res, err := controller.getEffectiveGatewayClassConfig(context.Background(), gw, gc)
		require.Error(t, err)
		require.Nil(t, res)
		require.Contains(t, err.Error(), "incorrect type for parametersRef")
	})
}
