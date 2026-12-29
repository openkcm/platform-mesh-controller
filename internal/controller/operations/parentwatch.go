/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package operations

import (
	"context"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	mchandler "sigs.k8s.io/multicluster-runtime/pkg/handler"
	"sigs.k8s.io/multicluster-runtime/pkg/multicluster"
	mcreconcile "sigs.k8s.io/multicluster-runtime/pkg/reconcile"

	operationsv1alpha1 "github.com/openkcm/platform-mesh-controller/api/operations/v1alpha1"
	"github.com/openkcm/platform-mesh-controller/api/shared"
)

var parentStateChanged = predicate.Funcs{
	UpdateFunc: func(e event.UpdateEvent) bool {
		return !equality.Semantic.DeepEqual(cryptoStateOf(e.ObjectOld), cryptoStateOf(e.ObjectNew))
	},
}

func cryptoStateOf(parent client.Object) *shared.CryptoState {
	switch key := parent.(type) {
	case *operationsv1alpha1.DomainKey:
		return key.Status.CryptoState
	case *operationsv1alpha1.ServiceKey:
		return key.Status.CryptoState
	default:
		return nil
	}
}

type childLister func(ctx context.Context, cl client.Client, parent client.Object) ([]types.NamespacedName, error)

func enqueueChildren(children childLister) mchandler.TypedEventHandlerFunc[client.Object, mcreconcile.Request] {
	return func(
		name multicluster.ClusterName, cl cluster.Cluster,
	) handler.TypedEventHandler[client.Object, mcreconcile.Request] {
		return mchandler.TypedEnqueueRequestsFromMapFunc[client.Object, mcreconcile.Request](
			func(ctx context.Context, parent client.Object) []mcreconcile.Request {
				keys, err := children(ctx, cl.GetClient(), parent)
				if err != nil {
					log.FromContext(ctx).Error(err, "Listing the keys under a parent failed",
						"cluster", name, "parent", client.ObjectKeyFromObject(parent))
					return nil
				}
				requests := make([]mcreconcile.Request, 0, len(keys))
				for _, key := range keys {
					requests = append(requests, mcreconcile.Request{NamespacedName: key})
				}
				return requests
			})(name, cl)
	}
}

func serviceKeysUnder(ctx context.Context, cl client.Client, parent client.Object) ([]types.NamespacedName, error) {
	serviceKeys := &operationsv1alpha1.ServiceKeyList{}
	if err := cl.List(ctx, serviceKeys); err != nil {
		return nil, err
	}
	var keys []types.NamespacedName
	for i := range serviceKeys.Items {
		sk := &serviceKeys.Items[i]
		if sk.Spec.DomainKeyRef == parent.GetName() && domainKeyNamespaceOf(sk) == parent.GetNamespace() {
			keys = append(keys, client.ObjectKeyFromObject(sk))
		}
	}
	return keys, nil
}

func dataEncryptionKeysUnder(
	ctx context.Context, cl client.Client, parent client.Object,
) ([]types.NamespacedName, error) {
	deks := &operationsv1alpha1.DataEncryptionKeyList{}
	if err := cl.List(ctx, deks, client.InNamespace(parent.GetNamespace())); err != nil {
		return nil, err
	}
	var keys []types.NamespacedName
	for i := range deks.Items {
		if deks.Items[i].Spec.ServiceKeyRef == parent.GetName() {
			keys = append(keys, client.ObjectKeyFromObject(&deks.Items[i]))
		}
	}
	return keys, nil
}
