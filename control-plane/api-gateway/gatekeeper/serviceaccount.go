// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package gatekeeper

import (
	"context"
	"errors"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	gwv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/hashicorp/consul-k8s/control-plane/api-gateway/common"
)

func (g *Gatekeeper) upsertServiceAccount(ctx context.Context, gateway gwv1.Gateway, config common.HelmConfig) error {
	// We only create a ServiceAccount if it's needed for RBAC or image pull secrets;
	// otherwise, we clean up if one was previously created.
	if config.AuthMethod == "" && !config.EnableOpenShift && len(config.ImagePullSecrets) == 0 {
		return g.deleteServiceAccount(ctx, types.NamespacedName{Namespace: gateway.Namespace, Name: gateway.Name})
	}

	serviceAccount := &corev1.ServiceAccount{}
	exists := false

	// Get ServiceAccount if it exists.
	err := g.Client.Get(ctx, g.namespacedName(gateway), serviceAccount)
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	} else if k8serrors.IsNotFound(err) {
		exists = false
	} else {
		exists = true
	}

	if exists {
		// Ensure we own the ServiceAccount.
		for _, ref := range serviceAccount.GetOwnerReferences() {
			if ref.UID == gateway.GetUID() && ref.Name == gateway.GetName() {
				// We found ourselves!
				return nil
			}
		}
		return errors.New("ServiceAccount not owned by controller")
	}

	// Create the ServiceAccount.
	serviceAccount = g.serviceAccount(gateway, config)
	if err := ctrl.SetControllerReference(&gateway, serviceAccount, g.Client.Scheme()); err != nil {
		return err
	}

	return g.Client.Create(ctx, serviceAccount)
}

func (g *Gatekeeper) deleteServiceAccount(ctx context.Context, gwName types.NamespacedName) error {
	if err := g.Client.Delete(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: gwName.Name, Namespace: gwName.Namespace}}); err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return nil
}

func (g *Gatekeeper) serviceAccount(gateway gwv1.Gateway, config common.HelmConfig) *corev1.ServiceAccount {
	labels := common.LabelsForGateway(&gateway)
	var annotations map[string]string
	if gateway.Spec.Infrastructure != nil {
		for k, v := range gateway.Spec.Infrastructure.Labels {
			if _, exists := labels[string(k)]; !exists {
				labels[string(k)] = string(v)
			}
		}
		if len(gateway.Spec.Infrastructure.Annotations) > 0 {
			annotations = make(map[string]string, len(gateway.Spec.Infrastructure.Annotations))
			for k, v := range gateway.Spec.Infrastructure.Annotations {
				annotations[string(k)] = string(v)
			}
		}
	}

	return &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Name:        gateway.Name,
			Namespace:   gateway.Namespace,
			Labels:      labels,
			Annotations: annotations,
		},
		ImagePullSecrets: config.ImagePullSecrets,
	}
}
