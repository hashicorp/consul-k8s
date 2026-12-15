// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package gatekeeper

import (
	"context"
	"testing"

	logrtest "github.com/go-logr/logr/testr"
	gwv1 "github.com/hashicorp/consul-k8s/control-plane/gateway07/gateway-api-0.7.1-custom/apis/v1beta1"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/hashicorp/consul-k8s/control-plane/api-gateway-custom/common"
	"github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
)

// TestGatekeeper_DeleteOnlyManagedObjects checks that deleting a Gateway's Service
// or ServiceAccount by name never removes an object the gatekeeper did not create,
// such as a user's own Service or ServiceAccount that shares the Gateway's name.
func TestGatekeeper_DeleteOnlyManagedObjects(t *testing.T) {
	t.Parallel()

	gateway := gwv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "apps"}}
	gwName := types.NamespacedName{Name: gateway.Name, Namespace: gateway.Namespace}
	otherGateway := gwv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "apps"}}

	meta := func(labels map[string]string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: gwName.Name, Namespace: gwName.Namespace, Labels: labels}
	}

	cases := map[string]struct {
		labels      map[string]string
		wantDeleted bool
	}{
		"managed by this gateway": {
			labels:      common.LabelsForGateway(&gateway),
			wantDeleted: true,
		},
		"no labels (user-owned object with the same name)": {
			labels:      nil,
			wantDeleted: false,
		},
		"labels of another gateway": {
			labels:      common.LabelsForGateway(&otherGateway),
			wantDeleted: false,
		},
		"managed label set to false": {
			labels: func() map[string]string {
				l := common.LabelsForGateway(&gateway)
				l[common.ManagedLabel] = "false"
				return l
			}(),
			wantDeleted: false,
		},
	}

	for name, c := range cases {
		c := c
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := runtime.NewScheme()
			require.NoError(t, corev1.AddToScheme(s))
			require.NoError(t, v1alpha1.AddToScheme(s))

			objs := []client.Object{
				&corev1.Service{ObjectMeta: meta(c.labels)},
				&corev1.ServiceAccount{ObjectMeta: meta(c.labels)},
			}
			k8sClient := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
			g := New(logrtest.New(t), k8sClient, nil, k8sClient)
			ctx := context.Background()

			require.NoError(t, g.deleteService(ctx, gwName))
			require.NoError(t, g.deleteServiceAccount(ctx, gwName))

			for _, obj := range []client.Object{&corev1.Service{}, &corev1.ServiceAccount{}} {
				err := k8sClient.Get(ctx, gwName, obj)
				if c.wantDeleted {
					require.True(t, k8serrors.IsNotFound(err), "%T should have been deleted, got err=%v", obj, err)
				} else {
					require.NoError(t, err, "%T should not have been deleted", obj)
				}
			}
		})
	}

	t.Run("nothing to delete", func(t *testing.T) {
		t.Parallel()

		s := runtime.NewScheme()
		require.NoError(t, corev1.AddToScheme(s))
		k8sClient := fake.NewClientBuilder().WithScheme(s).Build()
		g := New(logrtest.New(t), k8sClient, nil, k8sClient)

		require.NoError(t, g.deleteService(context.Background(), gwName))
		require.NoError(t, g.deleteServiceAccount(context.Background(), gwName))
	})

	t.Run("upsert with no service type keeps a user Service", func(t *testing.T) {
		t.Parallel()

		s := runtime.NewScheme()
		require.NoError(t, corev1.AddToScheme(s))
		require.NoError(t, v1alpha1.AddToScheme(s))
		k8sClient := fake.NewClientBuilder().WithScheme(s).WithObjects(&corev1.Service{ObjectMeta: meta(nil)}).Build()
		g := New(logrtest.New(t), k8sClient, nil, k8sClient)

		require.NoError(t, g.upsertService(context.Background(), gateway, v1alpha1.GatewayClassConfig{}, common.HelmConfig{}))
		require.NoError(t, k8sClient.Get(context.Background(), gwName, &corev1.Service{}))
	})
}

func TestIsManagedForGateway(t *testing.T) {
	t.Parallel()

	gateway := gwv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "apps"}}
	gwName := types.NamespacedName{Name: "gw", Namespace: "apps"}

	require.True(t, common.IsManagedForGateway(common.LabelsForGateway(&gateway), gwName))
	require.False(t, common.IsManagedForGateway(nil, gwName))
	require.False(t, common.IsManagedForGateway(common.LabelsForGateway(&gateway), types.NamespacedName{Name: "gw", Namespace: "other"}))
	require.False(t, common.IsManagedForGateway(map[string]string{common.ManagedLabel: "true"}, gwName))
}
