// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"fmt"

	gwv1beta1 "github.com/hashicorp/consul-k8s/control-plane/gateway07/gateway-api-0.7.1-custom/apis/v1beta1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	ComponentLabel = "component"
	nameLabel      = "gateway.consul.hashicorp.com/name"
	namespaceLabel = "gateway.consul.hashicorp.com/namespace"
	createdAtLabel = "gateway.consul.hashicorp.com/created"
	ManagedLabel   = "gateway.consul.hashicorp.com/managed"
	NameLabelTest  = "gateway.consul.hashicorp.com/name"
)

// LabelsForGateway formats the default labels that appear on objects managed by the controllers.
func LabelsForGateway(gateway *gwv1beta1.Gateway) map[string]string {
	return map[string]string{
		ComponentLabel: "api-gateway-consul",
		nameLabel:      gateway.Name,
		namespaceLabel: gateway.Namespace,
		createdAtLabel: fmt.Sprintf("%d", gateway.CreationTimestamp.Unix()),
		ManagedLabel:   "true",
	}
}

// IsManagedForGateway reports whether labels are the ones LabelsForGateway puts on
// the objects the controllers create for the named Gateway. Use it before deleting
// an object by the Gateway's name, so that an object which only shares that name,
// such as a user's own Service or ServiceAccount, is never removed.
func IsManagedForGateway(labels map[string]string, gateway types.NamespacedName) bool {
	return labels[ManagedLabel] == "true" &&
		labels[nameLabel] == gateway.Name &&
		labels[namespaceLabel] == gateway.Namespace
}

func GatewayFromPod(pod *corev1.Pod) (types.NamespacedName, bool) {
	if pod.Labels[ManagedLabel] == "true" {
		return types.NamespacedName{
			Name:      pod.Labels[nameLabel],
			Namespace: pod.Labels[namespaceLabel],
		}, true
	}
	return types.NamespacedName{}, false
}
