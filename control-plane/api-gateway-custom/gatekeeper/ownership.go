// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package gatekeeper

import (
	"context"
	"fmt"

	gwv1beta1 "github.com/hashicorp/consul-k8s/control-plane/gateway07/gateway-api-0.7.1-custom/apis/v1beta1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/hashicorp/consul-k8s/control-plane/api-gateway-custom/common"
)

func isOwnedByGateway(o client.Object, gateway gwv1beta1.Gateway) bool {
	for _, ref := range o.GetOwnerReferences() {
		if ref.UID == gateway.GetUID() && ref.Name == gateway.GetName() {
			// We found our gateway!
			return true
		}
	}
	return false
}

// deleteIfManaged deletes the object of obj's type named gwName, but only when it
// carries the labels the gatekeeper puts on the objects it creates for that
// Gateway. An object that merely shares the Gateway's name is left in place. The
// delete is preconditioned on the UID that was checked, so an object recreated in
// between is not removed either.
func (g *Gatekeeper) deleteIfManaged(ctx context.Context, gwName types.NamespacedName, obj client.Object) error {
	if err := g.Client.Get(ctx, gwName, obj); err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	if !common.IsManagedForGateway(obj.GetLabels(), gwName) {
		g.Log.V(1).Info(fmt.Sprintf("Not deleting %T %s/%s: it is not managed by Gateway %s/%s", obj, gwName.Namespace, gwName.Name, gwName.Namespace, gwName.Name))
		return nil
	}

	uid := obj.GetUID()
	if err := g.Client.Delete(ctx, obj, client.Preconditions{UID: &uid}); err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return nil
}
