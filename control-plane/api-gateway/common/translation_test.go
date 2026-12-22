// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	gwv1 "sigs.k8s.io/gateway-api/apis/v1"

	logrtest "github.com/go-logr/logr/testing"

	"github.com/hashicorp/consul/api"

	"github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
)

type fakeReferenceValidator struct{}

func (v fakeReferenceValidator) GatewayCanReferenceSecret(gateway gwv1.Gateway, secretRef gwv1.SecretObjectReference) bool {
	return true
}

func (v fakeReferenceValidator) HTTPRouteCanReferenceBackend(httproute gwv1.HTTPRoute, backendRef gwv1.BackendRef) bool {
	return true
}

func (v fakeReferenceValidator) TCPRouteCanReferenceBackend(tcpRoute gwv1.TCPRoute, backendRef gwv1.BackendRef) bool {
	return true
}

func TestTranslator_Namespace(t *testing.T) {
	testCases := []struct {
		EnableConsulNamespaces bool
		ConsulDestNamespace    string
		EnableK8sMirroring     bool
		MirroringPrefix        string
		Input, ExpectedOutput  string
	}{
		{
			EnableConsulNamespaces: false,
			ConsulDestNamespace:    "default",
			EnableK8sMirroring:     false,
			MirroringPrefix:        "",
			Input:                  "namespace-1",
			ExpectedOutput:         "",
		},
		{
			EnableConsulNamespaces: false,
			ConsulDestNamespace:    "default",
			EnableK8sMirroring:     true,
			MirroringPrefix:        "",
			Input:                  "namespace-1",
			ExpectedOutput:         "",
		},
		{
			EnableConsulNamespaces: false,
			ConsulDestNamespace:    "default",
			EnableK8sMirroring:     true,
			MirroringPrefix:        "pre-",
			Input:                  "namespace-1",
			ExpectedOutput:         "",
		},
		{
			EnableConsulNamespaces: true,
			ConsulDestNamespace:    "default",
			EnableK8sMirroring:     false,
			MirroringPrefix:        "",
			Input:                  "namespace-1",
			ExpectedOutput:         "default",
		},
		{
			EnableConsulNamespaces: true,
			ConsulDestNamespace:    "default",
			EnableK8sMirroring:     true,
			MirroringPrefix:        "",
			Input:                  "namespace-1",
			ExpectedOutput:         "namespace-1",
		},
		{
			EnableConsulNamespaces: true,
			ConsulDestNamespace:    "default",
			EnableK8sMirroring:     true,
			MirroringPrefix:        "pre-",
			Input:                  "namespace-1",
			ExpectedOutput:         "pre-namespace-1",
		},
	}

	for i, tc := range testCases {
		t.Run(fmt.Sprintf("%s_%d", t.Name(), i), func(t *testing.T) {
			translator := ResourceTranslator{
				EnableConsulNamespaces: tc.EnableConsulNamespaces,
				ConsulDestNamespace:    tc.ConsulDestNamespace,
				EnableK8sMirroring:     tc.EnableK8sMirroring,
				MirroringPrefix:        tc.MirroringPrefix,
			}
			assert.Equal(t, tc.ExpectedOutput, translator.Namespace(tc.Input))
		})
	}
}

func TestTranslator_ToAPIGateway(t *testing.T) {
	t.Parallel()
	k8sObjectName := "my-k8s-gw"
	k8sNamespace := "my-k8s-namespace"

	// gw status
	gwLastTransmissionTime := time.Now()

	// listener one configuration
	listenerOneName := "listener-one"
	listenerOneHostname := "*.consul.io"
	listenerOnePort := 3366
	listenerOneProtocol := "http"

	// listener one tls config
	listenerOneCertName := "one-cert"
	listenerOneCertK8sNamespace := "one-cert-ns"
	listenerOneCertConsulNamespace := "one-cert-ns"
	listenerOneCert := generateTestCertificate(t, "one-cert-ns", "one-cert")
	listenerOneMaxVersion := "TLSv1_2"
	listenerOneMinVersion := "TLSv1_3"
	listenerOneCipherSuites := []string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256", "TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256"}

	// listener one status
	listenerOneLastTransmissionTime := time.Now()

	// listener two configuration
	listenerTwoName := "listener-two"
	listenerTwoHostname := "*.consul.io"
	listenerTwoPort := 5432
	listenerTwoProtocol := "http"

	// listener one tls config
	listenerTwoCertName := "two-cert"
	listenerTwoCertK8sNamespace := "two-cert-ns"
	listenerTwoCertConsulNamespace := "two-cert-ns"
	listenerTwoCert := generateTestCertificate(t, "two-cert-ns", "two-cert")

	// listener two status
	listenerTwoLastTransmissionTime := time.Now()

	testCases := map[string]struct {
		annotations            map[string]string
		expectedGWName         string
		listenerOneK8sCertRefs []gwv1.SecretObjectReference
		listenerOneTLSOptions  map[gwv1.AnnotationKey]gwv1.AnnotationValue
	}{
		"gw name": {
			annotations:    make(map[string]string),
			expectedGWName: k8sObjectName,
			listenerOneK8sCertRefs: []gwv1.SecretObjectReference{
				{
					Name:      gwv1.ObjectName(listenerOneCertName),
					Namespace: PointerTo(gwv1.Namespace(listenerOneCertK8sNamespace)),
				},
			},
			listenerOneTLSOptions: map[gwv1.AnnotationKey]gwv1.AnnotationValue{
				TLSMaxVersionAnnotationKey:   gwv1.AnnotationValue(listenerOneMaxVersion),
				TLSMinVersionAnnotationKey:   gwv1.AnnotationValue(listenerOneMinVersion),
				TLSCipherSuitesAnnotationKey: gwv1.AnnotationValue(strings.Join(listenerOneCipherSuites, ",")),
			},
		},
		"when k8s has certs that are not referenced in consul": {
			annotations:    make(map[string]string),
			expectedGWName: k8sObjectName,
			listenerOneK8sCertRefs: []gwv1.SecretObjectReference{
				{
					Name:      gwv1.ObjectName(listenerOneCertName),
					Namespace: PointerTo(gwv1.Namespace(listenerOneCertK8sNamespace)),
				},
				{
					Name:      gwv1.ObjectName("cert that won't exist in the translated type"),
					Namespace: PointerTo(gwv1.Namespace(listenerOneCertK8sNamespace)),
				},
			},
			listenerOneTLSOptions: map[gwv1.AnnotationKey]gwv1.AnnotationValue{
				TLSMaxVersionAnnotationKey:   gwv1.AnnotationValue(listenerOneMaxVersion),
				TLSMinVersionAnnotationKey:   gwv1.AnnotationValue(listenerOneMinVersion),
				TLSCipherSuitesAnnotationKey: gwv1.AnnotationValue(strings.Join(listenerOneCipherSuites, ",")),
			},
		},
	}

	for name, tc := range testCases {
		tc := tc
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := gwv1.Gateway{
				TypeMeta: metav1.TypeMeta{
					Kind: "Gateway",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:        k8sObjectName,
					Namespace:   k8sNamespace,
					Annotations: tc.annotations,
				},
				Spec: gwv1.GatewaySpec{
					Listeners: []gwv1.Listener{
						{
							Name:     gwv1.SectionName(listenerOneName),
							Hostname: PointerTo(gwv1.Hostname(listenerOneHostname)),
							Port:     gwv1.PortNumber(listenerOnePort),
							Protocol: gwv1.ProtocolType(listenerOneProtocol),
							TLS: &gwv1.ListenerTLSConfig{
								CertificateRefs: tc.listenerOneK8sCertRefs,
								Options:         tc.listenerOneTLSOptions,
							},
						},
						{
							Name:     gwv1.SectionName(listenerTwoName),
							Hostname: PointerTo(gwv1.Hostname(listenerTwoHostname)),
							Port:     gwv1.PortNumber(listenerTwoPort),
							Protocol: gwv1.ProtocolType(listenerTwoProtocol),
							TLS: &gwv1.ListenerTLSConfig{
								CertificateRefs: []gwv1.SecretObjectReference{
									{
										Name:      gwv1.ObjectName(listenerTwoCertName),
										Namespace: PointerTo(gwv1.Namespace(listenerTwoCertK8sNamespace)),
									},
								},
							},
						},
					},
				},
				Status: gwv1.GatewayStatus{
					Conditions: []metav1.Condition{
						{
							Type:               string(gwv1.GatewayConditionAccepted),
							Status:             metav1.ConditionTrue,
							LastTransitionTime: metav1.Time{Time: gwLastTransmissionTime},
							Reason:             string(gwv1.GatewayReasonAccepted),
							Message:            "I'm accepted",
						},
					},
					Listeners: []gwv1.ListenerStatus{
						{
							Name:           gwv1.SectionName(listenerOneName),
							AttachedRoutes: 5,
							Conditions: []metav1.Condition{
								{
									Type:               string(gwv1.GatewayConditionReady),
									Status:             metav1.ConditionTrue,
									LastTransitionTime: metav1.Time{Time: listenerOneLastTransmissionTime},
									Reason:             string(gwv1.GatewayConditionReady),
									Message:            "I'm ready",
								},
							},
						},

						{
							Name:           gwv1.SectionName(listenerTwoName),
							AttachedRoutes: 3,
							Conditions: []metav1.Condition{
								{
									Type:               string(gwv1.GatewayConditionReady),
									Status:             metav1.ConditionTrue,
									LastTransitionTime: metav1.Time{Time: listenerTwoLastTransmissionTime},
									Reason:             string(gwv1.GatewayConditionReady),
									Message:            "I'm also ready",
								},
							},
						},
					},
				},
			}

			expectedConfigEntry := &api.APIGatewayConfigEntry{
				Kind: api.APIGateway,
				Name: tc.expectedGWName,
				Meta: map[string]string{
					constants.MetaKeyKubeNS:   k8sNamespace,
					constants.MetaKeyKubeName: k8sObjectName,
				},
				Listeners: []api.APIGatewayListener{
					{
						Name:     listenerOneName,
						Hostname: listenerOneHostname,
						Port:     listenerOnePort,
						Protocol: listenerOneProtocol,
						TLS: api.APIGatewayTLSConfiguration{
							Certificates: []api.ResourceReference{
								{
									Kind:      api.FileSystemCertificate,
									Name:      listenerOneCertName,
									Namespace: listenerOneCertConsulNamespace,
								},
							},
							CipherSuites: listenerOneCipherSuites,
							MaxVersion:   listenerOneMaxVersion,
							MinVersion:   listenerOneMinVersion,
						},
					},
					{
						Name:     listenerTwoName,
						Hostname: listenerTwoHostname,
						Port:     listenerTwoPort,
						Protocol: listenerTwoProtocol,
						TLS: api.APIGatewayTLSConfiguration{
							Certificates: []api.ResourceReference{
								{
									Kind:      api.FileSystemCertificate,
									Name:      listenerTwoCertName,
									Namespace: listenerTwoCertConsulNamespace,
								},
							},
							CipherSuites: nil,
							MaxVersion:   "",
							MinVersion:   "",
						},
					},
				},
				Status:    api.ConfigEntryStatus{},
				Namespace: k8sNamespace,
			}
			translator := ResourceTranslator{
				EnableConsulNamespaces: true,
				ConsulDestNamespace:    "",
				EnableK8sMirroring:     true,
				MirroringPrefix:        "",
			}

			resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
			resources.ReferenceCountCertificate(listenerOneCert)
			resources.ReferenceCountCertificate(listenerTwoCert)

			actualConfigEntry := translator.ToAPIGateway(input, resources, &v1alpha1.GatewayClassConfig{})

			if diff := cmp.Diff(expectedConfigEntry, actualConfigEntry); diff != "" {
				t.Errorf("Translator.GatewayToAPIGateway() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestTranslator_ToAPIGateway_GatewayLevelTLS(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		annotations map[string]string
		expectedTLS api.GatewayTLSConfig
	}{
		"tls-enabled=true sets gateway-level TLS.Enabled": {
			annotations: map[string]string{AnnotationTLSEnabled: TLSEnabledValue},
			expectedTLS: api.GatewayTLSConfig{Enabled: true},
		},
		"no annotation leaves gateway-level TLS at zero value": {
			annotations: map[string]string{},
			expectedTLS: api.GatewayTLSConfig{},
		},
		"unrecognized value leaves gateway-level TLS at zero value": {
			annotations: map[string]string{AnnotationTLSEnabled: "yes"},
			expectedTLS: api.GatewayTLSConfig{},
		},
	}

	for name, tc := range cases {
		tc := tc
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			input := gwv1.Gateway{
				TypeMeta:   metav1.TypeMeta{Kind: "Gateway"},
				ObjectMeta: metav1.ObjectMeta{Name: "my-gw", Namespace: "ns", Annotations: tc.annotations},
				Spec: gwv1.GatewaySpec{
					Listeners: []gwv1.Listener{
						{
							Name:     gwv1.SectionName("https"),
							Port:     gwv1.PortNumber(8443),
							Protocol: gwv1.ProtocolType("HTTPS"),
							TLS:      &gwv1.ListenerTLSConfig{},
						},
					},
				},
			}

			translator := ResourceTranslator{}
			resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))

			actual := translator.ToAPIGateway(input, resources, &v1alpha1.GatewayClassConfig{})

			require.Equal(t, tc.expectedTLS, actual.TLS)
		})
	}
}

func TestTranslator_ToAPIGateway_TLSWithSDS(t *testing.T) {
	t.Parallel()
	translator := ResourceTranslator{
		EnableConsulNamespaces: true,
		EnableK8sMirroring:     true,
	}

	gateway := gwv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-gateway",
			Namespace: "default",
			Annotations: map[string]string{
				TLSSDSClusterNameAnnotationKey:  "gateway-sds",
				TLSSDSCertResourceAnnotationKey: "default-cert",
			},
		},
		Spec: gwv1.GatewaySpec{
			Listeners: []gwv1.Listener{
				{
					Name:     "gateway-default-sds",
					Port:     8443,
					Protocol: gwv1.HTTPSProtocolType,
					TLS:      &gwv1.ListenerTLSConfig{},
				},
				{
					Name:     "listener-override-sds",
					Port:     9443,
					Protocol: gwv1.HTTPSProtocolType,
					TLS: &gwv1.ListenerTLSConfig{Options: map[gwv1.AnnotationKey]gwv1.AnnotationValue{
						gwv1.AnnotationKey(TLSSDSClusterNameAnnotationKey):  "listener-sds",
						gwv1.AnnotationKey(TLSSDSCertResourceAnnotationKey): "listener-cert",
					}},
				},
			},
		},
	}

	resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
	translated := translator.ToAPIGateway(gateway, resources, &v1alpha1.GatewayClassConfig{})

	require.Len(t, translated.Listeners, 2)
	require.NotNil(t, translated.Listeners[0].TLS.SDS)
	require.Equal(t, "gateway-sds", translated.Listeners[0].TLS.SDS.ClusterName)
	require.Equal(t, "default-cert", translated.Listeners[0].TLS.SDS.CertResource)
	require.Empty(t, translated.Listeners[0].TLS.Certificates)

	require.NotNil(t, translated.Listeners[1].TLS.SDS)
	require.Equal(t, "listener-sds", translated.Listeners[1].TLS.SDS.ClusterName)
	require.Equal(t, "listener-cert", translated.Listeners[1].TLS.SDS.CertResource)
	require.Empty(t, translated.Listeners[1].TLS.Certificates)
}

func TestTranslator_ToHTTPRoute(t *testing.T) {
	t.Parallel()
	type args struct {
		k8sHTTPRoute    gwv1.HTTPRoute
		services        []types.NamespacedName
		meshServices    []v1alpha1.MeshService
		externalFilters []client.Object
	}

	tests := map[string]struct {
		args args
		want api.HTTPRouteConfigEntry
	}{
		"base test": {
			args: args{
				k8sHTTPRoute: gwv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "k8s-http-route",
						Namespace:   "k8s-ns",
						Annotations: map[string]string{},
					},
					Spec: gwv1.HTTPRouteSpec{
						CommonRouteSpec: gwv1.CommonRouteSpec{
							ParentRefs: []gwv1.ParentReference{
								{
									Namespace:   PointerTo(gwv1.Namespace("k8s-gw-ns")),
									Name:        gwv1.ObjectName("api-gw"),
									Kind:        PointerTo(gwv1.Kind("Gateway")),
									SectionName: PointerTo(gwv1.SectionName("listener-1")),
								},
							},
						},
						Hostnames: []gwv1.Hostname{
							"host-name.example.com",
							"consul.io",
						},
						Rules: []gwv1.HTTPRouteRule{
							{
								Matches: []gwv1.HTTPRouteMatch{
									{
										Path: &gwv1.HTTPPathMatch{
											Type:  PointerTo(gwv1.PathMatchPathPrefix),
											Value: PointerTo("/v1"),
										},
										Headers: []gwv1.HTTPHeaderMatch{
											{
												Type:  PointerTo(gwv1.HeaderMatchExact),
												Name:  "my header match",
												Value: "the value",
											},
										},
										QueryParams: []gwv1.HTTPQueryParamMatch{
											{
												Type:  PointerTo(gwv1.QueryParamMatchExact),
												Name:  "search",
												Value: "term",
											},
										},
										Method: PointerTo(gwv1.HTTPMethodGet),
									},
								},
								Filters: []gwv1.HTTPRouteFilter{
									{
										RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
											Set: []gwv1.HTTPHeader{
												{
													Name:  "Magic",
													Value: "v2",
												},
												{
													Name:  "Another One",
													Value: "dj khaled",
												},
											},
											Add: []gwv1.HTTPHeader{
												{
													Name:  "add it on",
													Value: "the value",
												},
											},
											Remove: []string{"time to go"},
										},
										URLRewrite: &gwv1.HTTPURLRewriteFilter{
											Path: &gwv1.HTTPPathModifier{
												Type:               gwv1.PrefixMatchHTTPPathModifier,
												ReplacePrefixMatch: PointerTo("v1"),
											},
										},
									},
								},
								BackendRefs: []gwv1.HTTPBackendRef{
									{
										BackendRef: gwv1.BackendRef{
											BackendObjectReference: gwv1.BackendObjectReference{
												Name:      "service one",
												Namespace: PointerTo(gwv1.Namespace("other")),
											},
											Weight: PointerTo(int32(45)),
										},
										Filters: []gwv1.HTTPRouteFilter{
											{
												RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
													Set: []gwv1.HTTPHeader{
														{
															Name:  "svc - Magic",
															Value: "svc - v2",
														},
														{
															Name:  "svc - Another One",
															Value: "svc - dj khaled",
														},
													},
													Add: []gwv1.HTTPHeader{
														{
															Name:  "svc - add it on",
															Value: "svc - the value",
														},
													},
													Remove: []string{"svc - time to go"},
												},
												URLRewrite: &gwv1.HTTPURLRewriteFilter{
													Path: &gwv1.HTTPPathModifier{
														Type:               gwv1.PrefixMatchHTTPPathModifier,
														ReplacePrefixMatch: PointerTo("path"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				services: []types.NamespacedName{
					{Name: "service one", Namespace: "other"},
				},
			},
			want: api.HTTPRouteConfigEntry{
				Kind: api.HTTPRoute,
				Name: "k8s-http-route",
				Rules: []api.HTTPRouteRule{
					{
						Filters: api.HTTPFilters{
							Headers: []api.HTTPHeaderFilter{
								{
									Add: map[string]string{
										"add it on": "the value",
									},
									Remove: []string{"time to go"},
									Set: map[string]string{
										"Magic":       "v2",
										"Another One": "dj khaled",
									},
								},
							},
							URLRewrite: &api.URLRewrite{Path: "v1"},
						},
						ResponseFilters: api.HTTPResponseFilters{Headers: []api.HTTPHeaderFilter{}},
						Matches: []api.HTTPMatch{
							{
								Headers: []api.HTTPHeaderMatch{
									{
										Match: api.HTTPHeaderMatchExact,
										Name:  "my header match",
										Value: "the value",
									},
								},
								Method: api.HTTPMatchMethodGet,
								Path: api.HTTPPathMatch{
									Match: api.HTTPPathMatchPrefix,
									Value: "/v1",
								},
								Query: []api.HTTPQueryMatch{
									{
										Match: api.HTTPQueryMatchExact,
										Name:  "search",
										Value: "term",
									},
								},
							},
						},
						Services: []api.HTTPService{
							{
								Name:      "service one",
								Namespace: "other",
								Filters: api.HTTPFilters{
									Headers: []api.HTTPHeaderFilter{
										{
											Add: map[string]string{
												"svc - add it on": "svc - the value",
											},
											Remove: []string{"svc - time to go"},
											Set: map[string]string{
												"svc - Magic":       "svc - v2",
												"svc - Another One": "svc - dj khaled",
											},
										},
									},
									URLRewrite: &api.URLRewrite{
										Path: "path",
									},
								},
								ResponseFilters: api.HTTPResponseFilters{Headers: []api.HTTPHeaderFilter{}},
								Weight:          45,
							},
						},
					},
				},
				Hostnames: []string{
					"host-name.example.com",
					"consul.io",
				},
				Meta: map[string]string{
					constants.MetaKeyKubeNS:   "k8s-ns",
					constants.MetaKeyKubeName: "k8s-http-route",
				},
				Namespace: "k8s-ns",
			},
		},
		"dropping path rewrites that are not prefix match": {
			args: args{
				k8sHTTPRoute: gwv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "k8s-http-route",
						Namespace: "k8s-ns",
					},
					Spec: gwv1.HTTPRouteSpec{
						CommonRouteSpec: gwv1.CommonRouteSpec{
							ParentRefs: []gwv1.ParentReference{
								{
									Namespace:   PointerTo(gwv1.Namespace("k8s-gw-ns")),
									Name:        gwv1.ObjectName("api-gw"),
									SectionName: PointerTo(gwv1.SectionName("listener-1")),
									Kind:        PointerTo(gwv1.Kind("Gateway")),
								},
							},
						},
						Hostnames: []gwv1.Hostname{
							"host-name.example.com",
							"consul.io",
						},
						Rules: []gwv1.HTTPRouteRule{
							{
								Matches: []gwv1.HTTPRouteMatch{
									{
										Path: &gwv1.HTTPPathMatch{
											Type:  PointerTo(gwv1.PathMatchPathPrefix),
											Value: PointerTo("/v1"),
										},
										Headers: []gwv1.HTTPHeaderMatch{
											{
												Type:  PointerTo(gwv1.HeaderMatchExact),
												Name:  "my header match",
												Value: "the value",
											},
										},
										QueryParams: []gwv1.HTTPQueryParamMatch{
											{
												Type:  PointerTo(gwv1.QueryParamMatchExact),
												Name:  "search",
												Value: "term",
											},
										},
										Method: PointerTo(gwv1.HTTPMethodGet),
									},
								},
								Filters: []gwv1.HTTPRouteFilter{
									{
										RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
											Set: []gwv1.HTTPHeader{
												{
													Name:  "Magic",
													Value: "v2",
												},
												{
													Name:  "Another One",
													Value: "dj khaled",
												},
											},
											Add: []gwv1.HTTPHeader{
												{
													Name:  "add it on",
													Value: "the value",
												},
											},
											Remove: []string{"time to go"},
										},
										// THIS IS THE CHANGE
										URLRewrite: &gwv1.HTTPURLRewriteFilter{
											Path: &gwv1.HTTPPathModifier{
												Type:            gwv1.FullPathHTTPPathModifier,
												ReplaceFullPath: PointerTo("v1"),
											},
										},
									},
								},
								BackendRefs: []gwv1.HTTPBackendRef{
									{
										BackendRef: gwv1.BackendRef{
											BackendObjectReference: gwv1.BackendObjectReference{
												Name:      "service one",
												Namespace: PointerTo(gwv1.Namespace("some ns")),
											},
											Weight: PointerTo(int32(45)),
										},
										Filters: []gwv1.HTTPRouteFilter{
											{
												RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
													Set: []gwv1.HTTPHeader{
														{
															Name:  "svc - Magic",
															Value: "svc - v2",
														},
														{
															Name:  "svc - Another One",
															Value: "svc - dj khaled",
														},
													},
													Add: []gwv1.HTTPHeader{
														{
															Name:  "svc - add it on",
															Value: "svc - the value",
														},
													},
													Remove: []string{"svc - time to go"},
												},
												URLRewrite: &gwv1.HTTPURLRewriteFilter{
													Path: &gwv1.HTTPPathModifier{
														Type:               gwv1.PrefixMatchHTTPPathModifier,
														ReplacePrefixMatch: PointerTo("path"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				services: []types.NamespacedName{
					{Name: "service one", Namespace: "some ns"},
				},
			},
			want: api.HTTPRouteConfigEntry{
				Kind: api.HTTPRoute,
				Name: "k8s-http-route",
				Rules: []api.HTTPRouteRule{
					{
						Filters: api.HTTPFilters{
							Headers: []api.HTTPHeaderFilter{
								{
									Add: map[string]string{
										"add it on": "the value",
									},
									Remove: []string{"time to go"},
									Set: map[string]string{
										"Magic":       "v2",
										"Another One": "dj khaled",
									},
								},
							},
						},
						ResponseFilters: api.HTTPResponseFilters{
							Headers: []api.HTTPHeaderFilter{},
						},
						Matches: []api.HTTPMatch{
							{
								Headers: []api.HTTPHeaderMatch{
									{
										Match: api.HTTPHeaderMatchExact,
										Name:  "my header match",
										Value: "the value",
									},
								},
								Method: api.HTTPMatchMethodGet,
								Path: api.HTTPPathMatch{
									Match: api.HTTPPathMatchPrefix,
									Value: "/v1",
								},
								Query: []api.HTTPQueryMatch{
									{
										Match: api.HTTPQueryMatchExact,
										Name:  "search",
										Value: "term",
									},
								},
							},
						},
						Services: []api.HTTPService{
							{
								Name:      "service one",
								Namespace: "some ns",
								Filters: api.HTTPFilters{
									Headers: []api.HTTPHeaderFilter{
										{
											Add: map[string]string{
												"svc - add it on": "svc - the value",
											},
											Remove: []string{"svc - time to go"},
											Set: map[string]string{
												"svc - Magic":       "svc - v2",
												"svc - Another One": "svc - dj khaled",
											},
										},
									},
									URLRewrite: &api.URLRewrite{
										Path: "path",
									},
								},
								ResponseFilters: api.HTTPResponseFilters{
									Headers: []api.HTTPHeaderFilter{},
								},
								Weight: 45,
							},
						},
					},
				},
				Hostnames: []string{
					"host-name.example.com",
					"consul.io",
				},
				Meta: map[string]string{
					constants.MetaKeyKubeNS:   "k8s-ns",
					constants.MetaKeyKubeName: "k8s-http-route",
				},
				Namespace: "k8s-ns",
			},
		},
		"parent ref that is not registered with consul is dropped": {
			args: args{
				k8sHTTPRoute: gwv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "k8s-http-route",
						Namespace:   "k8s-ns",
						Annotations: map[string]string{},
					},
					Spec: gwv1.HTTPRouteSpec{
						CommonRouteSpec: gwv1.CommonRouteSpec{
							ParentRefs: []gwv1.ParentReference{
								{
									Namespace:   PointerTo(gwv1.Namespace("k8s-gw-ns")),
									Name:        gwv1.ObjectName("api-gw"),
									Kind:        PointerTo(gwv1.Kind("Gateway")),
									SectionName: PointerTo(gwv1.SectionName("listener-1")),
								},

								{
									Namespace:   PointerTo(gwv1.Namespace("k8s-gw-ns")),
									Name:        gwv1.ObjectName("consul don't know about me"),
									Kind:        PointerTo(gwv1.Kind("Gateway")),
									SectionName: PointerTo(gwv1.SectionName("listener-1")),
								},
							},
						},
						Hostnames: []gwv1.Hostname{
							"host-name.example.com",
							"consul.io",
						},
						Rules: []gwv1.HTTPRouteRule{
							{
								Matches: []gwv1.HTTPRouteMatch{
									{
										Path: &gwv1.HTTPPathMatch{
											Type:  PointerTo(gwv1.PathMatchPathPrefix),
											Value: PointerTo("/v1"),
										},
										Headers: []gwv1.HTTPHeaderMatch{
											{
												Type:  PointerTo(gwv1.HeaderMatchExact),
												Name:  "my header match",
												Value: "the value",
											},
										},
										QueryParams: []gwv1.HTTPQueryParamMatch{
											{
												Type:  PointerTo(gwv1.QueryParamMatchExact),
												Name:  "search",
												Value: "term",
											},
										},
										Method: PointerTo(gwv1.HTTPMethodGet),
									},
								},
								Filters: []gwv1.HTTPRouteFilter{
									{
										RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
											Set: []gwv1.HTTPHeader{
												{
													Name:  "Magic",
													Value: "v2",
												},
												{
													Name:  "Another One",
													Value: "dj khaled",
												},
											},
											Add: []gwv1.HTTPHeader{
												{
													Name:  "add it on",
													Value: "the value",
												},
											},
											Remove: []string{"time to go"},
										},
										URLRewrite: &gwv1.HTTPURLRewriteFilter{
											Path: &gwv1.HTTPPathModifier{
												Type:               gwv1.PrefixMatchHTTPPathModifier,
												ReplacePrefixMatch: PointerTo("v1"),
											},
										},
									},
								},
								BackendRefs: []gwv1.HTTPBackendRef{
									{
										BackendRef: gwv1.BackendRef{
											BackendObjectReference: gwv1.BackendObjectReference{
												Name:      "service one",
												Namespace: PointerTo(gwv1.Namespace("some ns")),
											},
											Weight: PointerTo(int32(45)),
										},
										Filters: []gwv1.HTTPRouteFilter{
											{
												RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
													Set: []gwv1.HTTPHeader{
														{
															Name:  "svc - Magic",
															Value: "svc - v2",
														},
														{
															Name:  "svc - Another One",
															Value: "svc - dj khaled",
														},
													},
													Add: []gwv1.HTTPHeader{
														{
															Name:  "svc - add it on",
															Value: "svc - the value",
														},
													},
													Remove: []string{"svc - time to go"},
												},
												URLRewrite: &gwv1.HTTPURLRewriteFilter{
													Path: &gwv1.HTTPPathModifier{
														Type:               gwv1.PrefixMatchHTTPPathModifier,
														ReplacePrefixMatch: PointerTo("path"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				services: []types.NamespacedName{
					{Name: "service one", Namespace: "some ns"},
				},
			},
			want: api.HTTPRouteConfigEntry{
				Kind: api.HTTPRoute,
				Name: "k8s-http-route",
				Rules: []api.HTTPRouteRule{
					{
						Filters: api.HTTPFilters{
							Headers: []api.HTTPHeaderFilter{
								{
									Add: map[string]string{
										"add it on": "the value",
									},
									Remove: []string{"time to go"},
									Set: map[string]string{
										"Magic":       "v2",
										"Another One": "dj khaled",
									},
								},
							},
							URLRewrite: &api.URLRewrite{Path: "v1"},
						},
						ResponseFilters: api.HTTPResponseFilters{
							Headers: []api.HTTPHeaderFilter{},
						},
						Matches: []api.HTTPMatch{
							{
								Headers: []api.HTTPHeaderMatch{
									{
										Match: api.HTTPHeaderMatchExact,
										Name:  "my header match",
										Value: "the value",
									},
								},
								Method: api.HTTPMatchMethodGet,
								Path: api.HTTPPathMatch{
									Match: api.HTTPPathMatchPrefix,
									Value: "/v1",
								},
								Query: []api.HTTPQueryMatch{
									{
										Match: api.HTTPQueryMatchExact,
										Name:  "search",
										Value: "term",
									},
								},
							},
						},
						Services: []api.HTTPService{
							{
								Name:      "service one",
								Namespace: "some ns",
								Filters: api.HTTPFilters{
									Headers: []api.HTTPHeaderFilter{
										{
											Add: map[string]string{
												"svc - add it on": "svc - the value",
											},
											Remove: []string{"svc - time to go"},
											Set: map[string]string{
												"svc - Magic":       "svc - v2",
												"svc - Another One": "svc - dj khaled",
											},
										},
									},
									URLRewrite: &api.URLRewrite{
										Path: "path",
									},
								},
								ResponseFilters: api.HTTPResponseFilters{
									Headers: []api.HTTPHeaderFilter{},
								},
								Weight: 45,
							},
						},
					},
				},
				Hostnames: []string{
					"host-name.example.com",
					"consul.io",
				},
				Meta: map[string]string{
					constants.MetaKeyKubeNS:   "k8s-ns",
					constants.MetaKeyKubeName: "k8s-http-route",
				},
				Namespace: "k8s-ns",
			},
		},
		"when section name on apigw is not supplied": {
			args: args{
				k8sHTTPRoute: gwv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "k8s-http-route",
						Namespace:   "k8s-ns",
						Annotations: map[string]string{},
					},
					Spec: gwv1.HTTPRouteSpec{
						CommonRouteSpec: gwv1.CommonRouteSpec{
							ParentRefs: []gwv1.ParentReference{
								{
									Namespace: PointerTo(gwv1.Namespace("k8s-gw-ns")),
									Name:      gwv1.ObjectName("api-gw"),
									Kind:      PointerTo(gwv1.Kind("Gateway")),
								},
							},
						},
						Hostnames: []gwv1.Hostname{
							"host-name.example.com",
							"consul.io",
						},
						Rules: []gwv1.HTTPRouteRule{
							{
								Matches: []gwv1.HTTPRouteMatch{
									{
										Path: &gwv1.HTTPPathMatch{
											Type:  PointerTo(gwv1.PathMatchPathPrefix),
											Value: PointerTo("/v1"),
										},
										Headers: []gwv1.HTTPHeaderMatch{
											{
												Type:  PointerTo(gwv1.HeaderMatchExact),
												Name:  "my header match",
												Value: "the value",
											},
										},
										QueryParams: []gwv1.HTTPQueryParamMatch{
											{
												Type:  PointerTo(gwv1.QueryParamMatchExact),
												Name:  "search",
												Value: "term",
											},
										},
										Method: PointerTo(gwv1.HTTPMethodGet),
									},
								},
								Filters: []gwv1.HTTPRouteFilter{
									{
										RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
											Set: []gwv1.HTTPHeader{
												{
													Name:  "Magic",
													Value: "v2",
												},
												{
													Name:  "Another One",
													Value: "dj khaled",
												},
											},
											Add: []gwv1.HTTPHeader{
												{
													Name:  "add it on",
													Value: "the value",
												},
											},
											Remove: []string{"time to go"},
										},
										URLRewrite: &gwv1.HTTPURLRewriteFilter{
											Path: &gwv1.HTTPPathModifier{
												Type:               gwv1.PrefixMatchHTTPPathModifier,
												ReplacePrefixMatch: PointerTo("v1"),
											},
										},
									},
								},
								BackendRefs: []gwv1.HTTPBackendRef{
									{
										// this ref should get dropped
										BackendRef: gwv1.BackendRef{
											BackendObjectReference: gwv1.BackendObjectReference{
												Name:      "service two",
												Namespace: PointerTo(gwv1.Namespace("some ns")),
											},
										},
									},
									{
										BackendRef: gwv1.BackendRef{
											BackendObjectReference: gwv1.BackendObjectReference{
												Name:      "some-service-part-three",
												Namespace: PointerTo(gwv1.Namespace("svc-ns")),
												Group:     PointerTo(gwv1.Group(v1alpha1.ConsulHashicorpGroup)),
												Kind:      PointerTo(gwv1.Kind(v1alpha1.MeshServiceKind)),
											},
										},
									},
									{
										BackendRef: gwv1.BackendRef{
											BackendObjectReference: gwv1.BackendObjectReference{
												Name:      "service one",
												Namespace: PointerTo(gwv1.Namespace("some ns")),
											},
											Weight: PointerTo(int32(45)),
										},
										Filters: []gwv1.HTTPRouteFilter{
											{
												RequestHeaderModifier: &gwv1.HTTPHeaderFilter{
													Set: []gwv1.HTTPHeader{
														{
															Name:  "svc - Magic",
															Value: "svc - v2",
														},
														{
															Name:  "svc - Another One",
															Value: "svc - dj khaled",
														},
													},
													Add: []gwv1.HTTPHeader{
														{
															Name:  "svc - add it on",
															Value: "svc - the value",
														},
													},
													Remove: []string{"svc - time to go"},
												},
												URLRewrite: &gwv1.HTTPURLRewriteFilter{
													Path: &gwv1.HTTPPathModifier{
														Type:               gwv1.PrefixMatchHTTPPathModifier,
														ReplacePrefixMatch: PointerTo("path"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				services: []types.NamespacedName{
					{Name: "service one", Namespace: "some ns"},
				},
				meshServices: []v1alpha1.MeshService{
					{ObjectMeta: metav1.ObjectMeta{Name: "some-service-part-three", Namespace: "svc-ns"}, Spec: v1alpha1.MeshServiceSpec{Name: "some-override"}},
				},
			},
			want: api.HTTPRouteConfigEntry{
				Kind: api.HTTPRoute,
				Name: "k8s-http-route",
				Rules: []api.HTTPRouteRule{
					{
						Filters: api.HTTPFilters{
							Headers: []api.HTTPHeaderFilter{
								{
									Add: map[string]string{
										"add it on": "the value",
									},
									Remove: []string{"time to go"},
									Set: map[string]string{
										"Magic":       "v2",
										"Another One": "dj khaled",
									},
								},
							},
							URLRewrite: &api.URLRewrite{Path: "v1"},
						},
						ResponseFilters: api.HTTPResponseFilters{
							Headers: []api.HTTPHeaderFilter{},
						},
						Matches: []api.HTTPMatch{
							{
								Headers: []api.HTTPHeaderMatch{
									{
										Match: api.HTTPHeaderMatchExact,
										Name:  "my header match",
										Value: "the value",
									},
								},
								Method: api.HTTPMatchMethodGet,
								Path: api.HTTPPathMatch{
									Match: api.HTTPPathMatchPrefix,
									Value: "/v1",
								},
								Query: []api.HTTPQueryMatch{
									{
										Match: api.HTTPQueryMatchExact,
										Name:  "search",
										Value: "term",
									},
								},
							},
						},
						Services: []api.HTTPService{
							{
								Name:      "some-override",
								Namespace: "svc-ns",
								Weight:    1,
								Filters:   api.HTTPFilters{Headers: []api.HTTPHeaderFilter{}},
								ResponseFilters: api.HTTPResponseFilters{
									Headers: []api.HTTPHeaderFilter{},
								},
							},
							{
								Name:      "service one",
								Namespace: "some ns",
								Filters: api.HTTPFilters{
									Headers: []api.HTTPHeaderFilter{
										{
											Add: map[string]string{
												"svc - add it on": "svc - the value",
											},
											Remove: []string{"svc - time to go"},
											Set: map[string]string{
												"svc - Magic":       "svc - v2",
												"svc - Another One": "svc - dj khaled",
											},
										},
									},
									URLRewrite: &api.URLRewrite{
										Path: "path",
									},
								},
								ResponseFilters: api.HTTPResponseFilters{
									Headers: []api.HTTPHeaderFilter{},
								},
								Weight: 45,
							},
						},
					},
				},
				Hostnames: []string{
					"host-name.example.com",
					"consul.io",
				},
				Meta: map[string]string{
					constants.MetaKeyKubeNS:   "k8s-ns",
					constants.MetaKeyKubeName: "k8s-http-route",
				},
				Namespace: "k8s-ns",
			},
		},
		"test with external filters": {
			args: args{
				k8sHTTPRoute: gwv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "k8s-http-route",
						Namespace:   "k8s-ns",
						Annotations: map[string]string{},
					},
					Spec: gwv1.HTTPRouteSpec{
						CommonRouteSpec: gwv1.CommonRouteSpec{
							ParentRefs: []gwv1.ParentReference{
								{
									Namespace:   PointerTo(gwv1.Namespace("k8s-gw-ns")),
									Name:        gwv1.ObjectName("api-gw"),
									Kind:        PointerTo(gwv1.Kind("Gateway")),
									SectionName: PointerTo(gwv1.SectionName("listener-1")),
								},
							},
						},
						Hostnames: []gwv1.Hostname{
							"host-name.example.com",
							"consul.io",
						},
						Rules: []gwv1.HTTPRouteRule{
							{
								Matches: []gwv1.HTTPRouteMatch{
									{
										Path: &gwv1.HTTPPathMatch{
											Type:  PointerTo(gwv1.PathMatchPathPrefix),
											Value: PointerTo("/v1"),
										},
										Headers: []gwv1.HTTPHeaderMatch{
											{
												Type:  PointerTo(gwv1.HeaderMatchExact),
												Name:  "my header match",
												Value: "the value",
											},
										},
										QueryParams: []gwv1.HTTPQueryParamMatch{
											{
												Type:  PointerTo(gwv1.QueryParamMatchExact),
												Name:  "search",
												Value: "term",
											},
										},
										Method: PointerTo(gwv1.HTTPMethodGet),
									},
								},
								Filters: []gwv1.HTTPRouteFilter{
									{
										ExtensionRef: &gwv1.LocalObjectReference{
											Name:  "test",
											Kind:  v1alpha1.RouteRetryFilterKind,
											Group: gwv1.Group(v1alpha1.GroupVersion.Group),
										},
									},
									{
										ExtensionRef: &gwv1.LocalObjectReference{
											Name:  "test-timeout-filter",
											Kind:  v1alpha1.RouteTimeoutFilterKind,
											Group: gwv1.Group(v1alpha1.GroupVersion.Group),
										},
									},
									{
										ExtensionRef: &gwv1.LocalObjectReference{
											Name:  "test-jwt-filter",
											Kind:  v1alpha1.RouteAuthFilterKind,
											Group: gwv1.Group(v1alpha1.GroupVersion.Group),
										},
									},
								},
								BackendRefs: []gwv1.HTTPBackendRef{
									{
										BackendRef: gwv1.BackendRef{
											BackendObjectReference: gwv1.BackendObjectReference{
												Name:      "service one",
												Namespace: PointerTo(gwv1.Namespace("other")),
											},
											Weight: PointerTo(int32(45)),
										},
										Filters: []gwv1.HTTPRouteFilter{
											{
												ExtensionRef: &gwv1.LocalObjectReference{
													Name:  "test",
													Kind:  v1alpha1.RouteRetryFilterKind,
													Group: "consul.hashicorp.com/v1alpha1",
												},
											},
										},
									},
								},
							},
						},
					},
				},
				services: []types.NamespacedName{
					{Name: "service one", Namespace: "other"},
				},
				externalFilters: []client.Object{
					&v1alpha1.RouteRetryFilter{
						TypeMeta: metav1.TypeMeta{
							Kind:       v1alpha1.RouteRetryFilterKind,
							APIVersion: "consul.hashicorp.com/v1alpha1",
						},
						ObjectMeta: metav1.ObjectMeta{
							Name:      "test",
							Namespace: "k8s-ns",
						},
						Spec: v1alpha1.RouteRetryFilterSpec{
							NumRetries:            ptr.To(uint32(3)),
							RetryOn:               []string{"cancelled"},
							RetryOnStatusCodes:    []uint32{500, 502},
							RetryOnConnectFailure: ptr.To(false),
						},
					},

					&v1alpha1.RouteRetryFilter{
						TypeMeta: metav1.TypeMeta{
							Kind:       v1alpha1.RouteRetryFilterKind,
							APIVersion: "consul.hashicorp.com/v1alpha1",
						},
						ObjectMeta: metav1.ObjectMeta{
							Name:      "test",
							Namespace: "other-namespace-even-though-same-name",
						},
						Spec: v1alpha1.RouteRetryFilterSpec{
							NumRetries:            ptr.To(uint32(3)),
							RetryOn:               []string{"don't"},
							RetryOnStatusCodes:    []uint32{404},
							RetryOnConnectFailure: ptr.To(true),
						},
					},

					&v1alpha1.RouteTimeoutFilter{
						TypeMeta: metav1.TypeMeta{
							Kind:       v1alpha1.RouteTimeoutFilterKind,
							APIVersion: "consul.hashicorp.com/v1alpha1",
						},
						ObjectMeta: metav1.ObjectMeta{
							Name:      "test-timeout-filter",
							Namespace: "k8s-ns",
						},
						Spec: v1alpha1.RouteTimeoutFilterSpec{
							RequestTimeout: metav1.Duration{Duration: 10},
							IdleTimeout:    metav1.Duration{Duration: 30},
						},
					},

					&v1alpha1.RouteAuthFilter{
						TypeMeta: metav1.TypeMeta{
							Kind:       v1alpha1.RouteAuthFilterKind,
							APIVersion: "consul.hashicorp.com/v1alpha1",
						},
						ObjectMeta: metav1.ObjectMeta{
							Name:      "test-jwt-filter",
							Namespace: "k8s-ns",
						},
						Spec: v1alpha1.RouteAuthFilterSpec{
							JWT: &v1alpha1.GatewayJWTRequirement{
								Providers: []*v1alpha1.GatewayJWTProvider{
									{
										Name: "test-jwt-provider",
										VerifyClaims: []*v1alpha1.GatewayJWTClaimVerification{
											{
												Path:  []string{"/okta"},
												Value: "okta",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			want: api.HTTPRouteConfigEntry{
				Kind: api.HTTPRoute,
				Name: "k8s-http-route",
				Rules: []api.HTTPRouteRule{
					{
						Filters: api.HTTPFilters{
							Headers:    []api.HTTPHeaderFilter{},
							URLRewrite: nil,
							RetryFilter: &api.RetryFilter{
								NumRetries:            3,
								RetryOn:               []string{"cancelled"},
								RetryOnStatusCodes:    []uint32{500, 502},
								RetryOnConnectFailure: false,
							},
							TimeoutFilter: &api.TimeoutFilter{
								RequestTimeout: time.Duration(10 * time.Nanosecond),
								IdleTimeout:    time.Duration(30 * time.Nanosecond),
							},
							JWT: &api.JWTFilter{
								Providers: []*api.APIGatewayJWTProvider{
									{
										Name: "test-jwt-provider",
										VerifyClaims: []*api.APIGatewayJWTClaimVerification{
											{
												Path:  []string{"/okta"},
												Value: "okta",
											},
										},
									},
								},
							},
						},
						ResponseFilters: api.HTTPResponseFilters{
							Headers: []api.HTTPHeaderFilter{},
						},
						Matches: []api.HTTPMatch{
							{
								Headers: []api.HTTPHeaderMatch{
									{
										Match: api.HTTPHeaderMatchExact,
										Name:  "my header match",
										Value: "the value",
									},
								},
								Method: api.HTTPMatchMethodGet,
								Path: api.HTTPPathMatch{
									Match: api.HTTPPathMatchPrefix,
									Value: "/v1",
								},
								Query: []api.HTTPQueryMatch{
									{
										Match: api.HTTPQueryMatchExact,
										Name:  "search",
										Value: "term",
									},
								},
							},
						},
						Services: []api.HTTPService{
							{
								Name:   "service one",
								Weight: 45,
								Filters: api.HTTPFilters{
									Headers: []api.HTTPHeaderFilter{},
									RetryFilter: &api.RetryFilter{
										NumRetries:            3,
										RetryOn:               []string{"cancelled"},
										RetryOnStatusCodes:    []uint32{500, 502},
										RetryOnConnectFailure: false,
									},
								},
								ResponseFilters: api.HTTPResponseFilters{
									Headers: []api.HTTPHeaderFilter{},
								},
								Namespace: "other",
							},
						},
					},
				},
				Hostnames: []string{
					"host-name.example.com",
					"consul.io",
				},
				Meta: map[string]string{
					constants.MetaKeyKubeNS:   "k8s-ns",
					constants.MetaKeyKubeName: "k8s-http-route",
				},
				Namespace: "k8s-ns",
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			tr := ResourceTranslator{
				EnableConsulNamespaces: true,
				EnableK8sMirroring:     true,
			}

			resources := NewResourceMap(tr, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
			for _, service := range tc.args.services {
				resources.AddService(service, service.Name)
			}
			for _, service := range tc.args.meshServices {
				resources.AddMeshService(service)
			}

			for _, filterToAdd := range tc.args.externalFilters {
				resources.AddExternalFilter(filterToAdd)
			}

			got := tr.ToHTTPRoute(tc.args.k8sHTTPRoute, resources)
			if diff := cmp.Diff(&tc.want, got); diff != "" {
				t.Errorf("Translator.ToHTTPRoute() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestTranslator_ToTCPRoute(t *testing.T) {
	t.Parallel()
	type args struct {
		k8sRoute     gwv1.TCPRoute
		services     []types.NamespacedName
		meshServices []v1alpha1.MeshService
	}
	tests := map[string]struct {
		args args
		want api.TCPRouteConfigEntry
	}{
		"base test": {
			args: args{
				k8sRoute: gwv1.TCPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "tcp-route",
						Namespace: "k8s-ns",
					},
					Spec: gwv1.TCPRouteSpec{
						Rules: []gwv1.TCPRouteRule{
							{
								BackendRefs: []gwv1.BackendRef{
									{
										BackendObjectReference: gwv1.BackendObjectReference{
											Name:      "some-service",
											Namespace: PointerTo(gwv1.Namespace("svc-ns")),
										},
										Weight: new(int32),
									},
								},
							},
							{
								BackendRefs: []gwv1.BackendRef{
									{
										BackendObjectReference: gwv1.BackendObjectReference{
											Name:      "some-service-part-two",
											Namespace: PointerTo(gwv1.Namespace("svc-ns")),
										},
										Weight: new(int32),
									},
									{
										BackendObjectReference: gwv1.BackendObjectReference{
											Group:     PointerTo(gwv1.Group(v1alpha1.ConsulHashicorpGroup)),
											Kind:      PointerTo(gwv1.Kind(v1alpha1.MeshServiceKind)),
											Name:      "some-service-part-three",
											Namespace: PointerTo(gwv1.Namespace("svc-ns")),
										},
										Weight: new(int32),
									},
								},
							},
						},
					},
				},
				services: []types.NamespacedName{
					{Name: "some-service", Namespace: "svc-ns"},
					{Name: "some-service-part-two", Namespace: "svc-ns"},
				},
				meshServices: []v1alpha1.MeshService{
					{ObjectMeta: metav1.ObjectMeta{Name: "some-service-part-three", Namespace: "svc-ns"}, Spec: v1alpha1.MeshServiceSpec{Name: "some-override"}},
				},
			},
			want: api.TCPRouteConfigEntry{
				Kind:      api.TCPRoute,
				Name:      "tcp-route",
				Namespace: "k8s-ns",
				Services: []api.TCPService{
					{
						Name:      "some-service",
						Partition: "",
						Namespace: "svc-ns",
					},
					{
						Name:      "some-service-part-two",
						Partition: "",
						Namespace: "svc-ns",
					},
					{
						Name:      "some-override",
						Partition: "",
						Namespace: "svc-ns",
					},
				},
				Meta: map[string]string{
					constants.MetaKeyKubeNS:   "k8s-ns",
					constants.MetaKeyKubeName: "tcp-route",
				},
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tr := ResourceTranslator{
				EnableConsulNamespaces: true,
				EnableK8sMirroring:     true,
			}

			resources := NewResourceMap(tr, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
			for _, service := range tt.args.services {
				resources.AddService(service, service.Name)
			}
			for _, service := range tt.args.meshServices {
				resources.AddMeshService(service)
			}

			got := tr.ToTCPRoute(tt.args.k8sRoute, resources)
			if diff := cmp.Diff(&tt.want, got); diff != "" {
				t.Errorf("Translator.TCPRouteToTCPRoute() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func generateTestCertificate(t *testing.T, namespace, name string) corev1.Secret {
	privateKey, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)

	usage := x509.KeyUsageCertSign
	expiration := time.Now().AddDate(10, 0, 0)

	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: "consul.test",
		},
		IsCA:                  true,
		NotBefore:             time.Now().Add(-10 * time.Minute),
		NotAfter:              expiration,
		SubjectKeyId:          []byte{1, 2, 3, 4, 6},
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		KeyUsage:              usage,
		BasicConstraintsValid: true,
	}
	caCert := cert
	caPrivateKey := privateKey

	data, err := x509.CreateCertificate(rand.Reader, cert, caCert, &privateKey.PublicKey, caPrivateKey)
	require.NoError(t, err)

	certBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: data,
	})

	privateKeyBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
	})

	return corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
		},
		Data: map[string][]byte{
			corev1.TLSCertKey:       certBytes,
			corev1.TLSPrivateKeyKey: privateKeyBytes,
		},
	}
}

func TestResourceTranslator_translateHTTPFilters(t1 *testing.T) {
	type fields struct {
		EnableConsulNamespaces bool
		ConsulDestNamespace    string
		EnableK8sMirroring     bool
		MirroringPrefix        string
		ConsulPartition        string
		Datacenter             string
	}
	type args struct {
		filters []gwv1.HTTPRouteFilter
	}
	tests := []struct {
		name                string
		fields              fields
		args                args
		want                api.HTTPFilters
		wantResponseFilters api.HTTPResponseFilters
	}{
		{
			name:   "no httproutemodifier set",
			fields: fields{},
			args: args{
				filters: []gwv1.HTTPRouteFilter{
					{
						URLRewrite: &gwv1.HTTPURLRewriteFilter{},
					},
				},
			},
			want: api.HTTPFilters{
				Headers:    []api.HTTPHeaderFilter{},
				URLRewrite: nil,
			},
			wantResponseFilters: api.HTTPResponseFilters{
				Headers: []api.HTTPHeaderFilter{},
			},
		},
	}
	for _, tt := range tests {
		t1.Run(tt.name, func(t1 *testing.T) {
			t := ResourceTranslator{
				EnableConsulNamespaces: tt.fields.EnableConsulNamespaces,
				ConsulDestNamespace:    tt.fields.ConsulDestNamespace,
				EnableK8sMirroring:     tt.fields.EnableK8sMirroring,
				MirroringPrefix:        tt.fields.MirroringPrefix,
				ConsulPartition:        tt.fields.ConsulPartition,
				Datacenter:             tt.fields.Datacenter,
			}
			requestHeaders, responseHeaders, _ := t.translateHTTPFilters(tt.args.filters, nil, "", nil)
			assert.Equalf(t1, tt.want, requestHeaders, "translateHTTPFilters(%v)", tt.args.filters)
			assert.Equalf(t1, tt.wantResponseFilters, responseHeaders, "translateHTTPFilters(%v)", tt.args.filters)
		})
	}
}

func TestResourceTranslator_translateRouteExtProcFilter(t *testing.T) {
	translator := ResourceTranslator{}

	for name, tc := range map[string]struct {
		routeExtProc *v1alpha1.RouteExtProc
		expected     api.ExtProcFilter
	}{
		"minimal filter without overrides": {
			routeExtProc: &v1alpha1.RouteExtProc{
				Spec: v1alpha1.RouteExtProcSpec{
					StatPrefix: "my-prefix",
					Mode:       "enabled",
				},
			},
			expected: api.ExtProcFilter{
				StatPrefix: "my-prefix",
				Mode:       "enabled",
			},
		},
		"override mode with empty overrides": {
			routeExtProc: &v1alpha1.RouteExtProc{
				Spec: v1alpha1.RouteExtProcSpec{
					Mode:      "override",
					Overrides: &v1alpha1.RouteExtProcOverrides{},
				},
			},
			expected: api.ExtProcFilter{
				Mode:      "override",
				Overrides: &api.ExtProcOverrides{},
			},
		},
		"override mode with nil processing": {
			routeExtProc: &v1alpha1.RouteExtProc{
				Spec: v1alpha1.RouteExtProcSpec{
					Mode: "override",
					Overrides: &v1alpha1.RouteExtProcOverrides{
						Processing: nil,
					},
				},
			},
			expected: api.ExtProcFilter{
				Mode:      "override",
				Overrides: &api.ExtProcOverrides{},
			},
		},
		"override mode with full processing directions": {
			routeExtProc: &v1alpha1.RouteExtProc{
				Spec: v1alpha1.RouteExtProcSpec{
					StatPrefix: "prefix",
					Mode:       "override",
					Overrides: &v1alpha1.RouteExtProcOverrides{
						Processing: &v1alpha1.RouteExtProcProcessing{
							Request: &v1alpha1.RouteExtProcProcessingDirection{
								HeadersMode:  "SEND",
								BodyMode:     "BUFFERED",
								TrailersMode: "SKIP",
								MaxBodyBytes: 1024,
							},
							Response: &v1alpha1.RouteExtProcProcessingDirection{
								HeadersMode:  "SKIP",
								BodyMode:     "STREAMED",
								TrailersMode: "SEND",
								MaxBodyBytes: 2048,
							},
						},
					},
				},
			},
			expected: api.ExtProcFilter{
				StatPrefix: "prefix",
				Mode:       "override",
				Overrides: &api.ExtProcOverrides{
					Processing: &api.ExtProcProcessing{
						Request: &api.ExtProcProcessingDirection{
							HeadersMode:  "SEND",
							BodyMode:     "BUFFERED",
							TrailersMode: "SKIP",
							MaxBodyBytes: 1024,
						},
						Response: &api.ExtProcProcessingDirection{
							HeadersMode:  "SKIP",
							BodyMode:     "STREAMED",
							TrailersMode: "SEND",
							MaxBodyBytes: 2048,
						},
					},
				},
			},
		},
		"override mode with only request processing": {
			routeExtProc: &v1alpha1.RouteExtProc{
				Spec: v1alpha1.RouteExtProcSpec{
					Mode: "override",
					Overrides: &v1alpha1.RouteExtProcOverrides{
						Processing: &v1alpha1.RouteExtProcProcessing{
							Request: &v1alpha1.RouteExtProcProcessingDirection{
								HeadersMode: "SEND",
							},
						},
					},
				},
			},
			expected: api.ExtProcFilter{
				Mode: "override",
				Overrides: &api.ExtProcOverrides{
					Processing: &api.ExtProcProcessing{
						Request: &api.ExtProcProcessingDirection{
							HeadersMode: "SEND",
						},
						Response: nil,
					},
				},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.expected, translator.translateRouteExtProcFilter(tc.routeExtProc))
		})
	}
}

func TestTranslateExtProcProcessingDirection(t *testing.T) {
	for name, tc := range map[string]struct {
		direction *v1alpha1.RouteExtProcProcessingDirection
		expected  *api.ExtProcProcessingDirection
	}{
		"nil direction returns nil": {
			direction: nil,
			expected:  nil,
		},
		"empty direction": {
			direction: &v1alpha1.RouteExtProcProcessingDirection{},
			expected:  &api.ExtProcProcessingDirection{},
		},
		"fully populated direction": {
			direction: &v1alpha1.RouteExtProcProcessingDirection{
				HeadersMode:  "SEND",
				BodyMode:     "BUFFERED_PARTIAL",
				TrailersMode: "SKIP",
				MaxBodyBytes: 4096,
			},
			expected: &api.ExtProcProcessingDirection{
				HeadersMode:  "SEND",
				BodyMode:     "BUFFERED_PARTIAL",
				TrailersMode: "SKIP",
				MaxBodyBytes: 4096,
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.expected, translateExtProcProcessingDirection(tc.direction))
		})
	}
}

func TestTranslator_ToHTTPRoute_BackendTLSSDSFilter(t *testing.T) {
	t.Parallel()

	translator := ResourceTranslator{EnableConsulNamespaces: true, EnableK8sMirroring: true}
	resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
	resources.AddService(types.NamespacedName{Namespace: "default", Name: "backend"}, "backend")
	resources.AddExternalFilter(&v1alpha1.RouteTLSSDSFilter{
		TypeMeta: metav1.TypeMeta{Kind: v1alpha1.RouteTLSSDSFilterKind},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "backend-sds",
			Namespace: "default",
		},
		Spec: v1alpha1.RouteTLSSDSFilterSpec{
			SDS: &v1alpha1.GatewayTLSSDSConfig{
				ClusterName:  "sds-cluster",
				CertResource: "backend-cert",
			},
		},
	})

	route := gwv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "default"},
		Spec: gwv1.HTTPRouteSpec{
			Rules: []gwv1.HTTPRouteRule{{
				BackendRefs: []gwv1.HTTPBackendRef{{
					BackendRef: gwv1.BackendRef{BackendObjectReference: gwv1.BackendObjectReference{Name: "backend"}},
					Filters: []gwv1.HTTPRouteFilter{{
						Type: gwv1.HTTPRouteFilterExtensionRef,
						ExtensionRef: &gwv1.LocalObjectReference{
							Group: gwv1.Group(v1alpha1.ConsulHashicorpGroup),
							Kind:  gwv1.Kind(v1alpha1.RouteTLSSDSFilterKind),
							Name:  "backend-sds",
						},
					}},
				}},
			}},
		},
	}

	out := translator.ToHTTPRoute(route, resources)
	require.Len(t, out.Rules, 1)
	require.Len(t, out.Rules[0].Services, 1)
	require.NotNil(t, out.Rules[0].Services[0].TLS)
	require.NotNil(t, out.Rules[0].Services[0].TLS.SDS)
	require.Equal(t, "sds-cluster", out.Rules[0].Services[0].TLS.SDS.ClusterName)
	require.Equal(t, "backend-cert", out.Rules[0].Services[0].TLS.SDS.CertResource)
}

func TestTranslator_ToHTTPRoute_BackendTLSSDSFilter_InheritsCluster(t *testing.T) {
	t.Parallel()

	translator := ResourceTranslator{EnableConsulNamespaces: true, EnableK8sMirroring: true}
	resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))

	gateway := gwv1.Gateway{
		TypeMeta: metav1.TypeMeta{Kind: KindGateway},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sds-gateway",
			Namespace: "default",
			Annotations: map[string]string{
				TLSSDSClusterNameAnnotationKey:  "inherited-sds-cluster",
				TLSSDSCertResourceAnnotationKey: "listener-cert",
			},
		},
		Spec: gwv1.GatewaySpec{
			Listeners: []gwv1.Listener{{
				Name:     "https",
				Port:     8443,
				Protocol: gwv1.HTTPSProtocolType,
				TLS:      &gwv1.ListenerTLSConfig{},
			}},
		},
	}
	resources.ReferenceCountGateway(gateway)
	resources.AddService(types.NamespacedName{Namespace: "default", Name: "backend"}, "backend")
	resources.AddExternalFilter(&v1alpha1.RouteTLSSDSFilter{
		TypeMeta: metav1.TypeMeta{Kind: v1alpha1.RouteTLSSDSFilterKind},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "backend-sds",
			Namespace: "default",
		},
		Spec: v1alpha1.RouteTLSSDSFilterSpec{
			SDS: &v1alpha1.GatewayTLSSDSConfig{
				ClusterName:  "",
				CertResource: "backend-cert",
			},
		},
	})

	httpsSection := gwv1.SectionName("https")
	route := gwv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "default"},
		Spec: gwv1.HTTPRouteSpec{
			CommonRouteSpec: gwv1.CommonRouteSpec{
				ParentRefs: []gwv1.ParentReference{{
					Name:        gwv1.ObjectName("sds-gateway"),
					SectionName: &httpsSection,
				}},
			},
			Rules: []gwv1.HTTPRouteRule{{
				BackendRefs: []gwv1.HTTPBackendRef{{
					BackendRef: gwv1.BackendRef{BackendObjectReference: gwv1.BackendObjectReference{Name: "backend"}},
					Filters: []gwv1.HTTPRouteFilter{{
						Type: gwv1.HTTPRouteFilterExtensionRef,
						ExtensionRef: &gwv1.LocalObjectReference{
							Group: gwv1.Group(v1alpha1.ConsulHashicorpGroup),
							Kind:  gwv1.Kind(v1alpha1.RouteTLSSDSFilterKind),
							Name:  "backend-sds",
						},
					}},
				}},
			}},
		},
	}

	out := translator.ToHTTPRoute(route, resources)
	require.Len(t, out.Rules, 1)
	require.Len(t, out.Rules[0].Services, 1)
	require.NotNil(t, out.Rules[0].Services[0].TLS)
	require.NotNil(t, out.Rules[0].Services[0].TLS.SDS)
	require.Equal(t, "inherited-sds-cluster", out.Rules[0].Services[0].TLS.SDS.ClusterName)
	require.Equal(t, "backend-cert", out.Rules[0].Services[0].TLS.SDS.CertResource)
}

func TestTranslator_ToHTTPRoute_NoBackendTLSSDSFilter(t *testing.T) {
	t.Parallel()

	translator := ResourceTranslator{EnableConsulNamespaces: true, EnableK8sMirroring: true}
	resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
	resources.AddService(types.NamespacedName{Namespace: "default", Name: "backend"}, "backend")

	route := gwv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "default"},
		Spec: gwv1.HTTPRouteSpec{
			Rules: []gwv1.HTTPRouteRule{{
				BackendRefs: []gwv1.HTTPBackendRef{{
					BackendRef: gwv1.BackendRef{BackendObjectReference: gwv1.BackendObjectReference{Name: "backend"}},
				}},
			}},
		},
	}

	out := translator.ToHTTPRoute(route, resources)
	require.Len(t, out.Rules, 1)
	require.Len(t, out.Rules[0].Services, 1)
	// No backend RouteTLSSDSFilter means no service-level override; listener SDS can remain the default.
	require.Nil(t, out.Rules[0].Services[0].TLS)
}

func newSectionNamePtr(s string) *gwv1.SectionName {
	sectionName := gwv1.SectionName(s)
	return &sectionName
}

func TestResourceTranslator_toAPIGatewayListener(t *testing.T) {
	type args struct {
		gateway  gwv1.Gateway
		listener gwv1.Listener
		gwcc     *v1alpha1.GatewayClassConfig
	}
	tests := []struct {
		name     string
		args     args
		policies []v1alpha1.GatewayPolicy
		want     api.APIGatewayListener
		want1    bool
	}{
		{
			name: "listener with jwt auth",
			policies: []v1alpha1.GatewayPolicy{
				{
					Spec: v1alpha1.GatewayPolicySpec{
						TargetRef: v1alpha1.PolicyTargetReference{
							Kind:        KindGateway,
							Name:        "test",
							Namespace:   "test",
							SectionName: newSectionNamePtr("test-listener"),
						},
						Override: &v1alpha1.GatewayPolicyConfig{
							JWT: &v1alpha1.GatewayJWTRequirement{
								Providers: []*v1alpha1.GatewayJWTProvider{
									{
										Name: "override-provider",
										VerifyClaims: []*v1alpha1.GatewayJWTClaimVerification{
											{
												Path:  []string{"path"},
												Value: "value",
											},
										},
									},
								},
							},
						},
						Default: &v1alpha1.GatewayPolicyConfig{JWT: &v1alpha1.GatewayJWTRequirement{
							Providers: []*v1alpha1.GatewayJWTProvider{
								{
									Name: "default-provider",
									VerifyClaims: []*v1alpha1.GatewayJWTClaimVerification{
										{
											Path:  []string{"path"},
											Value: "value",
										},
									},
								},
							},
						}},
					},
				},
			},
			args: args{
				gateway: gwv1.Gateway{
					TypeMeta: metav1.TypeMeta{
						Kind: KindGateway,
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test",
						Namespace: "test",
					},
					Spec: gwv1.GatewaySpec{
						Listeners: []gwv1.Listener{
							{
								Name:     "test-listener",
								Port:     80,
								Protocol: "HTTP",
							},
						},
					},
				},
				listener: gwv1.Listener{
					Name:     "test-listener",
					Port:     80,
					Protocol: "HTTP",
				},
				gwcc: &v1alpha1.GatewayClassConfig{
					Spec: v1alpha1.GatewayClassConfigSpec{},
				},
			},
			want: api.APIGatewayListener{
				Name:     "test-listener",
				Port:     80,
				Protocol: "http",
				Override: &api.APIGatewayPolicy{
					JWT: &api.APIGatewayJWTRequirement{
						Providers: []*api.APIGatewayJWTProvider{
							{
								Name: "override-provider",
								VerifyClaims: []*api.APIGatewayJWTClaimVerification{
									{
										Path:  []string{"path"},
										Value: "value",
									},
								},
							},
						},
					},
				},
				Default: &api.APIGatewayPolicy{
					JWT: &api.APIGatewayJWTRequirement{
						Providers: []*api.APIGatewayJWTProvider{
							{
								Name: "default-provider",
								VerifyClaims: []*api.APIGatewayJWTClaimVerification{
									{
										Path:  []string{"path"},
										Value: "value",
									},
								},
							},
						},
					},
				},
			},
			want1: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t1 *testing.T) {
			translator := ResourceTranslator{
				EnableConsulNamespaces: true,
				ConsulDestNamespace:    "",
				EnableK8sMirroring:     true,
				MirroringPrefix:        "",
			}

			resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
			for _, p := range tt.policies {
				resources.AddGatewayPolicy(&p)
			}
			got, got1 := translator.toAPIGatewayListener(tt.args.gateway, tt.args.listener, resources, tt.args.gwcc)
			assert.Equalf(t, tt.want, got, "toAPIGatewayListener(%v, %v, %v, %v)", tt.args.gateway, tt.args.listener, resources, tt.args.gwcc)
			assert.Equalf(t, tt.want1, got1, "toAPIGatewayListener(%v, %v, %v, %v)", tt.args.gateway, tt.args.listener, resources, tt.args.gwcc)
		})
	}
}

func TestResourceTranslator_toAPIGatewayListener_WithSDSAndCertificateRefs(t *testing.T) {
	t.Parallel()

	translator := ResourceTranslator{
		EnableConsulNamespaces: true,
		ConsulDestNamespace:    "",
		EnableK8sMirroring:     true,
		MirroringPrefix:        "",
	}

	resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
	resources.ReferenceCountCertificate(generateTestCertificate(t, "default", "gw-cert"))

	gateway := gwv1.Gateway{
		TypeMeta: metav1.TypeMeta{Kind: KindGateway},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
	}

	listener := gwv1.Listener{
		Name:     "https",
		Port:     8443,
		Protocol: gwv1.HTTPSProtocolType,
		TLS: &gwv1.ListenerTLSConfig{
			Options: map[gwv1.AnnotationKey]gwv1.AnnotationValue{
				gwv1.AnnotationKey(TLSSDSClusterNameAnnotationKey):  "sds-cluster",
				gwv1.AnnotationKey(TLSSDSCertResourceAnnotationKey): "listener-cert",
			},
			CertificateRefs: []gwv1.SecretObjectReference{{
				Name:      "gw-cert",
				Namespace: PointerTo(gwv1.Namespace("default")),
			}},
		},
	}

	got, ok := translator.toAPIGatewayListener(gateway, listener, resources, nil)
	require.True(t, ok)
	require.NotNil(t, got.TLS.SDS)
	require.Equal(t, "sds-cluster", got.TLS.SDS.ClusterName)
	require.Equal(t, "listener-cert", got.TLS.SDS.CertResource)

	expectedCert := translator.NonNormalizedConfigEntryReference(api.FileSystemCertificate, types.NamespacedName{Name: "gw-cert", Namespace: "default"})
	require.Contains(t, got.TLS.Certificates, expectedCert)
}

// TestResolveListenerProtocol verifies that the annotation-based protocol
// override selects the correct Consul listener protocol (RFC-0002).
func TestResolveListenerProtocol(t *testing.T) {
	t.Parallel()

	makeGateway := func(annotations map[string]string) gwv1.Gateway {
		return gwv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "edge",
				Namespace:   "default",
				Annotations: annotations,
			},
		}
	}
	makeListener := func(name string, protocol gwv1.ProtocolType) gwv1.Listener {
		return gwv1.Listener{Name: gwv1.SectionName(name), Protocol: protocol}
	}

	tests := []struct {
		name               string
		gatewayAnnotations map[string]string
		listener           gwv1.Listener
		wantProtocol       string
	}{
		{
			name: "grpc annotation overrides HTTP listener protocol",
			gatewayAnnotations: map[string]string{
				ListenerProtocolAnnotationPrefix + "grpc-listener" + ListenerProtocolAnnotationSuffix: "grpc",
			},
			listener:     makeListener("grpc-listener", gwv1.HTTPProtocolType),
			wantProtocol: "grpc",
		},
		{
			name: "http2 annotation overrides HTTP listener protocol",
			gatewayAnnotations: map[string]string{
				ListenerProtocolAnnotationPrefix + "h2" + ListenerProtocolAnnotationSuffix: "http2",
			},
			listener:     makeListener("h2", gwv1.HTTPProtocolType),
			wantProtocol: "http2",
		},
		{
			name: "annotation is case-insensitive",
			gatewayAnnotations: map[string]string{
				ListenerProtocolAnnotationPrefix + "grpc-listener" + ListenerProtocolAnnotationSuffix: "GRPC",
			},
			listener:     makeListener("grpc-listener", gwv1.HTTPProtocolType),
			wantProtocol: "grpc",
		},
		{
			name: "invalid annotation value falls back to protocol map",
			gatewayAnnotations: map[string]string{
				ListenerProtocolAnnotationPrefix + "grpc-listener" + ListenerProtocolAnnotationSuffix: "invalid-protocol",
			},
			listener:     makeListener("grpc-listener", gwv1.HTTPProtocolType),
			wantProtocol: "http", // falls back to listenerProtocolMap["http"]
		},
		{
			name:         "no annotation uses protocol map — HTTP",
			listener:     makeListener("web", gwv1.HTTPProtocolType),
			wantProtocol: "http",
		},
		{
			name:         "no annotation uses protocol map — HTTPS",
			listener:     makeListener("secure", gwv1.HTTPSProtocolType),
			wantProtocol: "http",
		},
		{
			name:         "no annotation uses protocol map — TCP",
			listener:     makeListener("tcp", gwv1.TCPProtocolType),
			wantProtocol: "tcp",
		},
		{
			name: "annotation on different section does not affect this listener",
			gatewayAnnotations: map[string]string{
				ListenerProtocolAnnotationPrefix + "other-listener" + ListenerProtocolAnnotationSuffix: "grpc",
			},
			listener:     makeListener("web", gwv1.HTTPProtocolType),
			wantProtocol: "http",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gw := makeGateway(tt.gatewayAnnotations)
			got := resolveListenerProtocol(gw, tt.listener)
			require.Equal(t, tt.wantProtocol, got)
		})
	}
}

// TestToAPIGatewayListener_ProtocolAnnotation verifies that the annotation-based
// protocol selection is propagated into the Consul api-gateway listener (RFC-0002).
func TestToAPIGatewayListener_ProtocolAnnotation(t *testing.T) {
	t.Parallel()

	translator := ResourceTranslator{
		EnableConsulNamespaces: false,
		ConsulDestNamespace:    "default",
	}

	for _, tc := range []struct {
		annotation   string
		wantProtocol string
	}{
		{"grpc", "grpc"},
		{"http2", "http2"},
	} {
		tc := tc
		t.Run(tc.annotation, func(t *testing.T) {
			t.Parallel()

			gateway := gwv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "edge",
					Namespace: "default",
					Annotations: map[string]string{
						ListenerProtocolAnnotationPrefix + "listener" + ListenerProtocolAnnotationSuffix: tc.annotation,
					},
				},
			}
			listener := gwv1.Listener{
				Name:     "listener",
				Port:     9080,
				Protocol: gwv1.HTTPProtocolType,
			}

			resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
			got, ok := translator.toAPIGatewayListener(gateway, listener, resources, nil)
			require.True(t, ok)
			require.Equal(t, tc.wantProtocol, got.Protocol,
				"expected Consul listener protocol %q from annotation %q", tc.wantProtocol, tc.annotation)
		})
	}
}

func TestTranslator_ToAPIGateway_Infrastructure(t *testing.T) {
	t.Parallel()

	translator := ResourceTranslator{
		EnableConsulNamespaces: false,
		ConsulDestNamespace:    "default",
	}

	gateway := gwv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "infra-gw",
			Namespace: "default",
		},
		Spec: gwv1.GatewaySpec{
			Infrastructure: &gwv1.GatewayInfrastructure{
				Labels: map[gwv1.LabelKey]gwv1.LabelValue{
					"env": "prod",
				},
				Annotations: map[gwv1.AnnotationKey]gwv1.AnnotationValue{
					"linkerd.io/inject": "enabled",
				},
				ParametersRef: &gwv1.LocalParametersReference{
					Group: gwv1.Group(v1alpha1.GroupVersion.Group),
					Kind:  gwv1.Kind(v1alpha1.GatewayClassConfigKind),
					Name:  "custom-config",
				},
			},
			Listeners: []gwv1.Listener{
				{
					Name:     "http",
					Port:     80,
					Protocol: gwv1.HTTPProtocolType,
				},
			},
		},
	}

	resources := NewResourceMap(translator, fakeReferenceValidator{}, logrtest.NewTestLogger(t))
	entry := translator.ToAPIGateway(gateway, resources, nil)
	require.NotNil(t, entry.Infrastructure)
	require.Equal(t, map[string]string{"env": "prod"}, entry.Infrastructure.Labels)
	require.Equal(t, map[string]string{"linkerd.io/inject": "enabled"}, entry.Infrastructure.Annotations)
	require.NotNil(t, entry.Infrastructure.ParametersRef)
	require.Equal(t, v1alpha1.GroupVersion.Group, entry.Infrastructure.ParametersRef.Group)
	require.Equal(t, v1alpha1.GatewayClassConfigKind, entry.Infrastructure.ParametersRef.Kind)
	require.Equal(t, "custom-config", entry.Infrastructure.ParametersRef.Name)
}
