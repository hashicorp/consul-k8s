// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package peering

import (
	"context"
	"testing"

	logrtest "github.com/go-logr/logr/testr"
	"github.com/hashicorp/consul/api"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
)

// TestAcceptor_OnlyWritesPeeringTokenSecrets checks that the acceptor never
// overwrites or deletes a Secret it did not create, even when the PeeringAcceptor
// names it in spec.peer.secret.name.
func TestAcceptor_OnlyWritesPeeringTokenSecrets(t *testing.T) {
	const ns = "apps"
	key := types.NamespacedName{Namespace: ns, Name: "db-creds"}
	acceptor := &v1alpha1.PeeringAcceptor{
		ObjectMeta: metav1.ObjectMeta{Name: "peer", Namespace: ns},
		Spec: v1alpha1.PeeringAcceptorSpec{
			Peer: &v1alpha1.Peer{Secret: &v1alpha1.Secret{Name: key.Name, Key: "data", Backend: "kubernetes"}},
		},
	}
	token := &api.PeeringGenerateTokenResponse{PeeringToken: "new-token"}

	newController := func(t *testing.T, objs ...*corev1.Secret) (*AcceptorController, *corev1.Secret) {
		s := runtime.NewScheme()
		require.NoError(t, corev1.AddToScheme(s))
		s.AddKnownTypes(v1alpha1.GroupVersion, &v1alpha1.PeeringAcceptor{}, &v1alpha1.PeeringAcceptorList{})
		b := fake.NewClientBuilder().WithScheme(s)
		for _, o := range objs {
			b = b.WithObjects(o)
		}
		return &AcceptorController{Client: b.Build(), Log: logrtest.New(t), Scheme: s}, &corev1.Secret{}
	}
	userSecret := func() *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: ns},
			Data:       map[string][]byte{"password": []byte("original")},
		}
	}

	t.Run("does not overwrite a user Secret", func(t *testing.T) {
		r, got := newController(t, userSecret())
		err := r.createOrUpdateK8sSecret(context.Background(), acceptor, token)
		require.Error(t, err)
		require.Contains(t, err.Error(), "is not a peering token secret managed by Consul")

		require.NoError(t, r.Get(context.Background(), key, got))
		require.Equal(t, "original", string(got.Data["password"]))
		require.NotContains(t, got.Data, "data")
	})

	t.Run("does not delete a user Secret", func(t *testing.T) {
		r, got := newController(t, userSecret())
		require.NoError(t, r.deleteK8sSecret(context.Background(), key.Name, ns))
		require.NoError(t, r.Get(context.Background(), key, got))
	})

	t.Run("creates, updates and deletes its own Secret", func(t *testing.T) {
		r, got := newController(t)
		ctx := context.Background()

		require.NoError(t, r.createOrUpdateK8sSecret(ctx, acceptor, token))
		require.NoError(t, r.Get(ctx, key, got))
		require.Equal(t, "true", got.Labels[constants.LabelPeeringToken])
		require.Equal(t, "new-token", string(got.Data["data"]))

		require.NoError(t, r.createOrUpdateK8sSecret(ctx, acceptor, &api.PeeringGenerateTokenResponse{PeeringToken: "rotated"}))
		require.NoError(t, r.Get(ctx, key, got))
		require.Equal(t, "rotated", string(got.Data["data"]))

		require.NoError(t, r.deleteK8sSecret(ctx, key.Name, ns))
		require.True(t, k8serrors.IsNotFound(r.Get(ctx, key, got)))
	})

	t.Run("deleting a missing Secret is not an error", func(t *testing.T) {
		r, _ := newController(t)
		require.NoError(t, r.deleteK8sSecret(context.Background(), key.Name, ns))
	})
}
