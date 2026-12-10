// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package webhook

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	mapset "github.com/deckarep/golang-set"
	jsonpatch "github.com/evanphx/json-patch"
	logrtest "github.com/go-logr/logr/testr"
	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
	"github.com/hashicorp/consul-k8s/control-plane/consul"
)

func TestHandle_ResidentMesh(t *testing.T) {
	s := runtime.NewScheme()
	s.AddKnownTypes(schema.GroupVersion{Group: "", Version: "v1"}, &corev1.Pod{})
	decoder := admission.NewDecoder(s)

	etcResolv, err := os.CreateTemp("", "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(etcResolv.Name()) })
	_, err = etcResolv.WriteString("nameserver 10.96.0.10\nsearch default.svc.cluster.local\n")
	require.NoError(t, err)

	appPod := func(annotations map[string]string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", Annotations: annotations},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name:  "web",
				Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}},
				ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{Port: intstr.FromString("http")},
				}},
				LivenessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
					TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt(9090)},
				}},
			}}},
		}
	}

	cases := map[string]struct {
		nsLabels       map[string]string
		pod            *corev1.Pod
		featureOn      bool
		expectResident bool
		expectErr      string
		// disableMultiport sets DisableMultiportRegistration.
		disableMultiport bool
	}{
		"pod annotation opts in": {
			pod:            appPod(map[string]string{constants.KeyResidentMesh: "true"}),
			featureOn:      true,
			expectResident: true,
		},
		"namespace label opts in without connect-inject annotation": {
			nsLabels:       map[string]string{constants.KeyResidentMesh: "true"},
			pod:            appPod(nil),
			featureOn:      true,
			expectResident: true,
		},
		"pod annotation opts out of resident namespace": {
			nsLabels:  map[string]string{constants.KeyResidentMesh: "true"},
			pod:       appPod(map[string]string{constants.KeyResidentMesh: "false"}),
			featureOn: true,
		},
		"feature disabled falls back to sidecar": {
			pod: appPod(map[string]string{constants.KeyResidentMesh: "true"}),
		},
		"multiple services per pod are rejected": {
			pod: appPod(map[string]string{
				constants.KeyResidentMesh:   "true",
				constants.AnnotationService: "web,web-admin",
			}),
			featureOn: true,
			expectErr: "multiple services per pod",
		},
		"native multiport pods are accepted": {
			pod: appPod(map[string]string{
				constants.KeyResidentMesh: "true",
				constants.AnnotationPort:  "http,admin",
			}),
			featureOn:      true,
			expectResident: true,
		},
		"native multiport honours disabled multiport registration": {
			pod: appPod(map[string]string{
				constants.KeyResidentMesh: "true",
				constants.AnnotationPort:  "http,admin",
			}),
			featureOn:        true,
			disableMultiport: true,
			expectErr:        "multi-port Consul service registration is disabled",
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default", Labels: c.nsLabels}}
			w := MeshWebhook{
				Log:                          logrtest.New(t),
				AllowK8sNamespacesSet:        mapset.NewSetWith("*"),
				DenyK8sNamespacesSet:         mapset.NewSet(),
				RequireAnnotation:            true,
				EnableResidentMesh:           c.featureOn,
				DisableMultiportRegistration: c.disableMultiport,
				ResidentInboundPort:          15006,
				ResidentOutboundPort:         15001,
				ResidentProxyMark:            1337,
				EnableConsulDNS:              true,
				ReleaseNamespace:             "consul",
				etcResolvFile:                etcResolv.Name(),
				decoder:                      decoder,
				Clientset:                    fake.NewSimpleClientset(ns),
			}
			// A user must not be able to pre-set CNI-owned keys.
			c.pod.Annotations = withDefaults(c.pod.Annotations, map[string]string{
				constants.AnnotationResidentNetNS: "/proc/1/ns/net",
			})
			raw, err := json.Marshal(c.pod)
			require.NoError(t, err)

			resp := w.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
				Namespace: "default",
				Object:    runtime.RawExtension{Raw: raw},
			}})
			if c.expectErr != "" {
				require.False(t, resp.Allowed)
				require.Contains(t, resp.Result.Message, c.expectErr)
				return
			}
			require.True(t, resp.Allowed, resp.Result)

			patchJSON, err := json.Marshal(resp.Patches)
			require.NoError(t, err)
			patch, err := jsonpatch.DecodePatch(patchJSON)
			require.NoError(t, err)
			patched, err := patch.Apply(raw)
			require.NoError(t, err)
			var out corev1.Pod
			require.NoError(t, json.Unmarshal(patched, &out))

			if !c.expectResident {
				require.NotContains(t, out.Annotations, constants.KeyResidentMeshStatus)
				require.NotContains(t, out.Labels, constants.KeyResidentMesh)
				return
			}

			require.NotContains(t, out.Annotations, constants.AnnotationResidentNetNS)
			require.Len(t, out.Spec.Containers, 1, "resident pods must not get a sidecar")
			require.Empty(t, out.Spec.InitContainers, "resident pods must not get an init container")
			require.Empty(t, out.Spec.Volumes)
			require.Equal(t, constants.Injected, out.Annotations[constants.KeyInjectStatus])
			require.Equal(t, constants.ResidentMeshStatusWaiting, out.Annotations[constants.KeyResidentMeshStatus])
			require.Equal(t, constants.LabelResidentMeshEnabled, out.Labels[constants.KeyResidentMesh])
			require.Equal(t, constants.Injected, out.Labels[constants.KeyInjectStatus])
			require.NotContains(t, out.Annotations, constants.KeyTransparentProxyStatus)
			require.NotContains(t, out.Annotations, constants.AnnotationRedirectTraffic)

			var cfg residentRedirectConfig
			require.NoError(t, json.Unmarshal([]byte(out.Annotations[constants.AnnotationResidentRedirectConfig]), &cfg))
			require.Equal(t, residentRedirectConfig{
				InboundPort:   15006,
				OutboundPort:  15001,
				ProxyMark:     1337,
				ConsulDNSIP:   "127.0.0.1",
				ConsulDNSPort: 8600,
				ProbePorts:    []string{"8080", "9090"},
			}, cfg)

			require.Equal(t, corev1.DNSNone, out.Spec.DNSPolicy)
			require.Equal(t, []string{"127.0.0.1", "10.96.0.10"}, out.Spec.DNSConfig.Nameservers)
		})
	}
}

func TestHandle_StripsResidentKeysFromSidecarPods(t *testing.T) {
	s := runtime.NewScheme()
	s.AddKnownTypes(schema.GroupVersion{Group: "", Version: "v1"}, &corev1.Pod{})
	w := MeshWebhook{
		Log:                   logrtest.New(t),
		AllowK8sNamespacesSet: mapset.NewSetWith("*"),
		DenyK8sNamespacesSet:  mapset.NewSet(),
		decoder:               admission.NewDecoder(s),
		Clientset:             defaultTestClientWithNamespace(),
		ConsulConfig:          &consul.Config{HTTPPort: 8500, GRPCPort: 8502},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "default",
			Annotations: map[string]string{
				constants.KeyResidentMeshStatus:   constants.ResidentMeshStatusWaiting,
				constants.AnnotationResidentNetNS: "/proc/1/ns/net",
			},
			Labels: map[string]string{constants.KeyResidentMesh: constants.LabelResidentMeshEnabled},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "web"}}},
	}
	raw, err := json.Marshal(pod)
	require.NoError(t, err)
	resp := w.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Namespace: "default",
		Object:    runtime.RawExtension{Raw: raw},
	}})
	require.True(t, resp.Allowed, resp.Result)

	patchJSON, err := json.Marshal(resp.Patches)
	require.NoError(t, err)
	patch, err := jsonpatch.DecodePatch(patchJSON)
	require.NoError(t, err)
	patched, err := patch.Apply(raw)
	require.NoError(t, err)
	var out corev1.Pod
	require.NoError(t, json.Unmarshal(patched, &out))
	require.NotContains(t, out.Annotations, constants.KeyResidentMeshStatus)
	require.NotContains(t, out.Annotations, constants.AnnotationResidentNetNS)
	require.NotContains(t, out.Labels, constants.KeyResidentMesh)
}

func withDefaults(m map[string]string, extra map[string]string) map[string]string {
	if m == nil {
		m = map[string]string{}
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}
