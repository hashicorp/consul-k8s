// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package v1alpha1

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	capi "github.com/hashicorp/consul/api"

	"github.com/hashicorp/consul-k8s/control-plane/api/common"
)

func forwardedClientCertDefaults(f *ForwardedClientCert) *ServiceDefaults {
	return &ServiceDefaults{
		ObjectMeta: metav1.ObjectMeta{Name: "echo"},
		Spec:       ServiceDefaultsSpec{ForwardedClientCert: f},
	}
}

func TestServiceDefaults_ForwardedClientCert_ToConsul(t *testing.T) {
	t.Run("unset is not sent", func(t *testing.T) {
		got := forwardedClientCertDefaults(nil).ToConsul("dc1").(*capi.ServiceConfigEntry)
		require.Nil(t, got.ForwardedClientCert)
	})

	t.Run("trusted sources are converted", func(t *testing.T) {
		got := forwardedClientCertDefaults(&ForwardedClientCert{
			TrustedSources: []ForwardedClientCertSource{
				{Name: "gw"},
				{Name: "edge-gw", Namespace: "ns1", Partition: "edge"},
			},
		}).ToConsul("dc1").(*capi.ServiceConfigEntry)

		require.Equal(t, &capi.ForwardedClientCertConfig{
			TrustedSources: []capi.ForwardedClientCertSource{
				{Name: "gw"},
				{Name: "edge-gw", Namespace: "ns1", Partition: "edge"},
			},
		}, got.ForwardedClientCert)
	})
}

func TestServiceDefaults_ForwardedClientCert_MatchesConsul(t *testing.T) {
	kube := forwardedClientCertDefaults(&ForwardedClientCert{
		TrustedSources: []ForwardedClientCertSource{{Name: "gw"}},
	})
	entry := func(src capi.ForwardedClientCertSource) *capi.ServiceConfigEntry {
		return &capi.ServiceConfigEntry{
			Kind: capi.ServiceDefaults,
			Name: "echo",
			ForwardedClientCert: &capi.ForwardedClientCertConfig{
				TrustedSources: []capi.ForwardedClientCertSource{src},
			},
		}
	}

	// Consul fills in the namespace and partition when they are left empty, and
	// that must not make the resource look out of sync forever.
	require.True(t, kube.MatchesConsul(entry(capi.ForwardedClientCertSource{Name: "gw"})))
	require.True(t, kube.MatchesConsul(entry(capi.ForwardedClientCertSource{Name: "gw", Namespace: "default", Partition: "default"})))

	// A different gateway, or a removed list, is a real difference.
	require.False(t, kube.MatchesConsul(entry(capi.ForwardedClientCertSource{Name: "other"})))
	require.False(t, kube.MatchesConsul(&capi.ServiceConfigEntry{Kind: capi.ServiceDefaults, Name: "echo"}))
	require.False(t, forwardedClientCertDefaults(nil).MatchesConsul(entry(capi.ForwardedClientCertSource{Name: "gw"})))
	require.True(t, forwardedClientCertDefaults(nil).MatchesConsul(&capi.ServiceConfigEntry{Kind: capi.ServiceDefaults, Name: "echo"}))
}

func TestServiceDefaults_ForwardedClientCert_Validate(t *testing.T) {
	cases := map[string]struct {
		input *ForwardedClientCert
		meta  common.ConsulMeta
		err   string
	}{
		"unset": {input: nil},
		"empty": {input: &ForwardedClientCert{}},
		"one gateway": {
			input: &ForwardedClientCert{TrustedSources: []ForwardedClientCertSource{{Name: "gw"}}},
		},
		"name is required": {
			input: &ForwardedClientCert{TrustedSources: []ForwardedClientCertSource{{Name: " "}}},
			err:   `spec.forwardedClientCert.trustedSources[0].name: Required value`,
		},
		"wildcard is rejected": {
			input: &ForwardedClientCert{TrustedSources: []ForwardedClientCertSource{{Name: "*"}}},
			err:   `a wildcard is not allowed`,
		},
		"duplicate": {
			input: &ForwardedClientCert{TrustedSources: []ForwardedClientCertSource{{Name: "gw"}, {Name: "gw"}}},
			err:   `spec.forwardedClientCert.trustedSources[1]: Duplicate value`,
		},
		"partition needs partitions": {
			input: &ForwardedClientCert{TrustedSources: []ForwardedClientCertSource{{Name: "gw", Partition: "edge"}}},
			err:   `spec.forwardedClientCert.trustedSources[0].partition`,
		},
		"namespace needs namespaces": {
			input: &ForwardedClientCert{TrustedSources: []ForwardedClientCertSource{{Name: "gw", Namespace: "ns1"}}},
			err:   `spec.forwardedClientCert.trustedSources[0].namespace`,
		},
		"namespace and partition with enterprise": {
			input: &ForwardedClientCert{TrustedSources: []ForwardedClientCertSource{{Name: "gw", Namespace: "ns1", Partition: "edge"}}},
			meta:  common.ConsulMeta{PartitionsEnabled: true, NamespacesEnabled: true},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := forwardedClientCertDefaults(tc.input).Validate(tc.meta)
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
}

func TestServiceDefaults_ForwardedClientCert_DeepCopy(t *testing.T) {
	orig := forwardedClientCertDefaults(&ForwardedClientCert{
		TrustedSources: []ForwardedClientCertSource{{Name: "gw"}},
	})
	cp := orig.DeepCopy()
	cp.Spec.ForwardedClientCert.TrustedSources[0].Name = "changed"
	require.Equal(t, "gw", orig.Spec.ForwardedClientCert.TrustedSources[0].Name)
}
