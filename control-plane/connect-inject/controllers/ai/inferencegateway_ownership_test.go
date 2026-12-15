// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ai

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// TestInferenceGatewayReconcileService_DoesNotTakeOverForeignService checks that
// the controller refuses to patch a Service it does not own, instead of rewriting
// the ports and labels of a user's Service that has the InferenceGateway's name.
func TestInferenceGatewayReconcileService_DoesNotTakeOverForeignService(t *testing.T) {
	igw := minimalIGW("foo", "ns-a", "pool")
	userService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      igw.Name,
			Namespace: igw.Namespace,
			Labels:    map[string]string{"owner": "user"},
		},
		Spec: corev1.ServiceSpec{
			Ports: []corev1.ServicePort{{Name: "http", Port: 8080}},
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(igwScheme(t)).WithObjects(userService).Build()
	cfg, watcher := consulMockServer(t)
	controller := igwController(t, k8sClient, cfg, watcher)

	err := controller.reconcileService(context.Background(), igw)
	require.Error(t, err)
	require.Contains(t, err.Error(), "is not owned by InferenceGateway")

	got := &corev1.Service{}
	require.NoError(t, k8sClient.Get(context.Background(), types.NamespacedName{Namespace: igw.Namespace, Name: igw.Name}, got))
	require.Equal(t, map[string]string{"owner": "user"}, got.Labels)
	require.Len(t, got.Spec.Ports, 1)
	require.Equal(t, int32(8080), got.Spec.Ports[0].Port)
}

// TestInferenceGatewayReconcileService_UpdatesOwnService checks that the
// controller still creates and then reconciles the Service it owns.
func TestInferenceGatewayReconcileService_UpdatesOwnService(t *testing.T) {
	igw := minimalIGW("foo", "ns-a", "pool")
	k8sClient := fake.NewClientBuilder().WithScheme(igwScheme(t)).Build()
	cfg, watcher := consulMockServer(t)
	controller := igwController(t, k8sClient, cfg, watcher)

	require.NoError(t, controller.reconcileService(context.Background(), igw))
	require.NoError(t, controller.reconcileService(context.Background(), igw))

	got := &corev1.Service{}
	require.NoError(t, k8sClient.Get(context.Background(), types.NamespacedName{Namespace: igw.Namespace, Name: igw.Name}, got))
	require.True(t, metav1.IsControlledBy(got, igw))
	require.Equal(t, "consul-connect-inject", got.Labels[labelManagedBy])
}
