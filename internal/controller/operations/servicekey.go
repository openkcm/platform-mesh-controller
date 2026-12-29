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
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
	mcbuilder "sigs.k8s.io/multicluster-runtime/pkg/builder"
	mcmanager "sigs.k8s.io/multicluster-runtime/pkg/manager"
	"sigs.k8s.io/multicluster-runtime/pkg/multicluster"
	mcreconcile "sigs.k8s.io/multicluster-runtime/pkg/reconcile"

	operationsv1alpha1 "github.com/openkcm/platform-mesh-controller/api/operations/v1alpha1"
	"github.com/openkcm/platform-mesh-controller/api/shared"
	"github.com/openkcm/platform-mesh-controller/internal/openkcmapi"
)

const (
	serviceKeyFinalizer = "operations.openkcm.io/servicekey-cleanup"
	// A service key sits one tier below the domain key it hangs off.
	serviceKeyKind       = "L3"
	serviceKeyNamePrefix = "servicekey:"
	reasonDomainKeyInUse = "DomainKeyInUse"
)

// ServiceKeyReconciler reconciles a ServiceKey object across KCP workspaces.
//
// In v0.7.0 the spec dropped the `activate` boolean. ServiceKey lifecycle
// now mirrors whatever OpenKCM reports - the reconciler creates the key,
// activates it once material is ready, and reflects the six-value lifecycle
// (PreActive|Active|Suspended|Deactivated|Compromised|Destroyed) back into
// status as OpenKCM transitions it.
type ServiceKeyReconciler struct {
	APIClient        KeyBackend
	Manager          mcmanager.Manager
	AccountNamespace string
}

// +kubebuilder:rbac:groups=operations.openkcm.io,resources=servicekeys,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=servicekeys/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=servicekeys/finalizers,verbs=update
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=domainkeys,verbs=get;list;watch
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=tenants,verbs=get

// Reconcile handles ServiceKey create/update/delete events from KCP workspaces.
func (r *ServiceKeyReconciler) Reconcile(ctx context.Context, req mcreconcile.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx).WithValues("cluster", req.ClusterName)

	cl, err := r.clusterClient(ctx, req.ClusterName)
	if err != nil {
		return ctrl.Result{}, err
	}

	sk := &operationsv1alpha1.ServiceKey{}
	if err := cl.Get(ctx, req.NamespacedName, sk); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !sk.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, cl, sk)
	}

	if controllerutil.AddFinalizer(sk, serviceKeyFinalizer) {
		if err := cl.Update(ctx, sk); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	// Fetched up-front because the child≤parent invariant clamps the
	// effective desired lifecycle by the parent's actual state.
	dk, result, ok := r.parentDomainKey(ctx, cl, sk)
	if !ok {
		return result, nil
	}
	domainKeyState := shared.LifecycleState("")
	if dk.Status.CryptoState != nil {
		domainKeyState = dk.Status.CryptoState.LifecycleState
	}

	serviceKeyState := shared.LifecycleState("")
	if sk.Status.CryptoState != nil {
		serviceKeyState = sk.Status.CryptoState.LifecycleState
	}
	effectiveDesired := effectiveDesiredLifecycle(sk.Spec.Lifecycle, domainKeyState, serviceKeyState)
	desired := desiredLifecycleState(effectiveDesired)
	if sk.Status.CryptoState != nil &&
		sk.Status.CryptoState.LifecycleState == desired &&
		sk.Status.ObservedGeneration == sk.Generation {
		return ctrl.Result{}, nil
	}

	if !hasKeyID(sk.Status.CryptoState) {
		if !hasKeyID(dk.Status.CryptoState) {
			return ctrl.Result{}, r.setPendingCondition(ctx, cl, sk, reasonDomainKeyNotActive,
				fmt.Sprintf("Waiting for DomainKey %q to be registered in the backend", dk.Name))
		}
		return r.createServiceKey(ctx, cl, sk, dk)
	}

	// The key exists - drive it to Active. Lifecycle is owned by OpenKCM;
	// reflect whatever the backend reports and trigger activation while
	// the state is PreActive.
	keyID := sk.Status.CryptoState.ID
	keyResp, err := r.APIClient.GetKey(ctx, keyID)
	if err != nil {
		return ctrl.Result{}, err
	}
	switch keyResp.ProcessingState {
	case processingStateReady:
	case processingStateFailed:
		r.setFailedCondition(ctx, cl, sk, reasonKeyProcessingFailed,
			"The backend failed to process the ServiceKey; see its log.")
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	default:
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}

	if keyResp.LifecycleState != "" {
		sk.Status.CryptoState.LifecycleState = shared.LifecycleState(keyResp.LifecycleState)
	}

	if waitsForParent(sk.Status.CryptoState.LifecycleState, sk.Spec.Lifecycle, domainKeyState) {
		return ctrl.Result{}, r.setPendingCondition(ctx, cl, sk, reasonDomainKeyNotActive,
			fmt.Sprintf("Registered in the backend; activated once DomainKey %q is Active", dk.Name))
	}

	version := keyResp.Version
	if sk.Status.CryptoState.LifecycleState == shared.LifecyclePreActive && desired == shared.LifecycleActive {
		activateResp, err := r.APIClient.ActivateKey(ctx, keyID)
		if err != nil {
			return ctrl.Result{}, err
		}
		if !activationDone(activateResp) {
			return ctrl.Result{RequeueAfter: pollInterval}, r.setPendingCondition(ctx, cl, sk, reasonActivating,
				"Activation requested; waiting for the backend to generate the key material and store it.")
		}
		sk.Status.CryptoState.LifecycleState = shared.LifecycleState(activateResp.LifecycleState)
		version = activateResp.Version
	}
	if sk.Status.CryptoState.LifecycleState == shared.LifecycleActive {
		if serviceKeyState == shared.LifecyclePreActive {
			logger.Info("ServiceKey activated in OpenKCM", "keyID", keyID, "version", version)
			recordServiceKeyActivation(sk, version)
		}
		r.setReady(sk, reasonKeyMaterialBound, "ServiceKey is at lifecycle "+string(sk.Status.CryptoState.LifecycleState))
	}

	// Lifecycle reconcile (Active ⇄ Suspended). Effective desired is
	// clamped by the parent DomainKey above.
	newState, transitioned, err := reconcileLifecycle(
		ctx, r.APIClient, sk.Status.CryptoState.ID,
		sk.Status.CryptoState.LifecycleState, effectiveDesired,
	)
	if err != nil {
		r.setFailedCondition(ctx, cl, sk, "LifecycleTransitionFailed", err.Error())
		return ctrl.Result{}, err
	}
	if transitioned {
		now := metav1.Now()
		sk.Status.CryptoState.LifecycleState = newState
		sk.Status.CryptoState.LastRotatedAt = &now
		if newState == shared.LifecycleSuspended {
			meta.SetStatusCondition(&sk.Status.Conditions, metav1.Condition{
				Type:               readyType,
				Status:             metav1.ConditionFalse,
				Reason:             reasonSuspended,
				Message:            "ServiceKey suspended per spec.lifecycle.",
				ObservedGeneration: sk.Generation,
			})
		} else {
			r.setReady(sk, reasonKeyMaterialBound, "ServiceKey re-activated.")
		}
	}
	sk.Status.ObservedGeneration = sk.Generation
	if err := cl.Status().Update(ctx, sk); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func recordServiceKeyActivation(sk *operationsv1alpha1.ServiceKey, version int32) {
	now := metav1.Now()
	keyID := sk.Status.CryptoState.ID
	sk.Status.CryptoState.Version = version
	sk.Status.CryptoState.LastRotatedAt = &now
	sk.Status.OperationID = keyID
	sk.Status.ReconciliationStatus = &shared.ReconciliationStatus{
		Success:            true,
		Message:            "ServiceKey activated in OpenKCM.",
		InternalKeyID:      keyID,
		LastTransitionTime: &now,
	}
}

func (r *ServiceKeyReconciler) createServiceKey(ctx context.Context, cl client.Client, sk *operationsv1alpha1.ServiceKey, dk *operationsv1alpha1.DomainKey) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	takenBy, err := instanceDomainKeyTakenBy(ctx, cl, sk, dk)
	if err != nil {
		return ctrl.Result{}, err
	}
	if takenBy != "" {
		r.setFailedCondition(ctx, cl, sk, reasonDomainKeyInUse,
			fmt.Sprintf("Instance DomainKey %q already serves ServiceKey %q", dk.Name, takenBy))
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}

	account, err := resolveAccount(ctx, cl, r.AccountNamespace)
	if err != nil {
		r.setFailedCondition(ctx, cl, sk, "TenantResolutionFailed", err.Error())
		return ctrl.Result{}, err
	}
	tenantID, err := resolveTenantID(ctx, cl, account)
	if err != nil {
		r.setFailedCondition(ctx, cl, sk, "TenantResolutionFailed", err.Error())
		return ctrl.Result{}, err
	}
	if tenantID == "" {
		r.setFailedCondition(ctx, cl, sk, "AwaitingTenant", "Tenant is not registered in the backend yet; waiting.")
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}

	keyResp, err := r.APIClient.CreateKey(ctx, openkcmapi.CreateKeyRequest{
		TenantID: tenantID,
		Kind:     serviceKeyKind,
		Name:     serviceKeyOpenKCMName(sk),
		ParentID: dk.Status.CryptoState.ID,
		Labels:   kryptonKeyLabels(account, sk.Namespace),
	})
	if err != nil {
		r.setFailedCondition(ctx, cl, sk, "KeyCreateFailed", err.Error())
		return ctrl.Result{}, err
	}

	logger.Info("ServiceKey created in OpenKCM", "keyID", keyResp.ID, "parentKeyID", dk.Status.CryptoState.ID)
	sk.Status.CryptoState = &shared.CryptoState{
		ID:             keyResp.ID,
		LifecycleState: shared.LifecyclePreActive,
	}
	sk.Status.OperationID = keyResp.ID
	now := metav1.Now()
	sk.Status.ReconciliationStatus = &shared.ReconciliationStatus{
		Success:            true,
		Message:            "ServiceKey created in OpenKCM; awaiting activation.",
		InternalKeyID:      keyResp.ID,
		LastTransitionTime: &now,
	}
	meta.SetStatusCondition(&sk.Status.Conditions, metav1.Condition{
		Type:               readyType,
		Status:             metav1.ConditionFalse,
		Reason:             reasonProcess,
		Message:            "ServiceKey created, waiting for processing to complete",
		ObservedGeneration: sk.Generation,
	})
	sk.Status.ObservedGeneration = sk.Generation
	if err := cl.Status().Update(ctx, sk); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: pollInterval}, nil
}

func serviceKeyOpenKCMName(sk *operationsv1alpha1.ServiceKey) string {
	return serviceKeyNamePrefix + sk.Namespace + "." + sk.Name
}

func domainKeyNamespaceOf(sk *operationsv1alpha1.ServiceKey) string {
	if sk.Spec.DomainKeyNamespace != "" {
		return sk.Spec.DomainKeyNamespace
	}
	return sk.Namespace
}

func instanceDomainKeyTakenBy(
	ctx context.Context,
	cl client.Client,
	sk *operationsv1alpha1.ServiceKey,
	dk *operationsv1alpha1.DomainKey,
) (string, error) {
	if dk.Spec.Scope != operationsv1alpha1.DomainKeyScopeInstance {
		return "", nil
	}
	sks := &operationsv1alpha1.ServiceKeyList{}
	if err := cl.List(ctx, sks, client.InNamespace(sk.Namespace)); err != nil {
		return "", err
	}
	holder := sk
	for i := range sks.Items {
		other := &sks.Items[i]
		if other.Spec.DomainKeyRef == dk.Name && domainKeyNamespaceOf(other) == dk.Namespace &&
			other.DeletionTimestamp.IsZero() && servesBefore(other, holder) {
			holder = other
		}
	}
	if holder.Name == sk.Name {
		return "", nil
	}
	return holder.Name, nil
}

func servesBefore(a, b *operationsv1alpha1.ServiceKey) bool {
	aHasKey := a.Status.CryptoState != nil && a.Status.CryptoState.ID != ""
	bHasKey := b.Status.CryptoState != nil && b.Status.CryptoState.ID != ""
	if aHasKey != bHasKey {
		return aHasKey
	}
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Name < b.Name
}

// parentDomainKey resolves the DomainKey in the ServiceKey's namespace or, for a System
// DomainKey, in the account namespace. When ok is false the caller returns result.
func (r *ServiceKeyReconciler) parentDomainKey(
	ctx context.Context,
	cl client.Client,
	sk *operationsv1alpha1.ServiceKey,
) (dk *operationsv1alpha1.DomainKey, result ctrl.Result, ok bool) {
	dkNamespace := domainKeyNamespaceOf(sk)
	if dkNamespace != sk.Namespace && dkNamespace != defaultAccountNamespace(r.AccountNamespace) {
		r.setFailedCondition(ctx, cl, sk, "DomainKeyNamespaceNotAllowed",
			fmt.Sprintf("DomainKey namespace %q is neither the ServiceKey's nor the account namespace", dkNamespace))
		return nil, ctrl.Result{}, false
	}
	dk = &operationsv1alpha1.DomainKey{}
	dkName := types.NamespacedName{Namespace: dkNamespace, Name: sk.Spec.DomainKeyRef}
	if err := cl.Get(ctx, dkName, dk); err != nil {
		log.FromContext(ctx).Info("Referenced DomainKey not found, will retry", "domainKey", sk.Spec.DomainKeyRef)
		r.setFailedCondition(ctx, cl, sk, "DomainKeyNotFound",
			fmt.Sprintf("Referenced DomainKey %q not found: %v", sk.Spec.DomainKeyRef, err))
		return nil, ctrl.Result{RequeueAfter: pollInterval}, false
	}
	if dkNamespace != sk.Namespace && dk.Spec.Scope != operationsv1alpha1.DomainKeyScopeSystem {
		r.setFailedCondition(ctx, cl, sk, "DomainKeyNotShared",
			fmt.Sprintf("DomainKey %q in namespace %q is not a System DomainKey", dk.Name, dkNamespace))
		return nil, ctrl.Result{}, false
	}
	return dk, ctrl.Result{}, true
}

func (r *ServiceKeyReconciler) setReady(sk *operationsv1alpha1.ServiceKey, reason, message string) {
	meta.SetStatusCondition(&sk.Status.Conditions, metav1.Condition{
		Type:               readyType,
		Status:             metav1.ConditionTrue,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: sk.Generation,
	})
	meta.SetStatusCondition(&sk.Status.Conditions, metav1.Condition{
		Type:               providerSyncedType,
		Status:             metav1.ConditionTrue,
		Reason:             reasonSyncSuccessful,
		Message:            "ServiceKey synced to OpenKCM",
		ObservedGeneration: sk.Generation,
	})
}

func (r *ServiceKeyReconciler) handleDeletion(ctx context.Context, cl client.Client, sk *operationsv1alpha1.ServiceKey) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	if !controllerutil.ContainsFinalizer(sk, serviceKeyFinalizer) {
		return ctrl.Result{}, nil
	}

	if sk.Status.CryptoState != nil && sk.Status.CryptoState.ID != "" {
		if err := r.APIClient.DeleteKey(ctx, sk.Status.CryptoState.ID); err != nil {
			logger.Error(err, "Failed to delete ServiceKey in OpenKCM; will retry", "keyID", sk.Status.CryptoState.ID)
			r.setFailedCondition(ctx, cl, sk, reasonDeleteFailed, "Deleting the ServiceKey in OpenKCM failed: "+err.Error())
			return ctrl.Result{}, err
		}
		logger.Info("ServiceKey deleted from OpenKCM", "keyID", sk.Status.CryptoState.ID)
	}

	controllerutil.RemoveFinalizer(sk, serviceKeyFinalizer)
	if err := cl.Update(ctx, sk); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *ServiceKeyReconciler) SetupWithManager(mgr mcmanager.Manager) error {
	r.Manager = mgr
	return mcbuilder.ControllerManagedBy(mgr).
		Named("operations-servicekey").
		For(&operationsv1alpha1.ServiceKey{}).
		Watches(&operationsv1alpha1.DomainKey{}, enqueueChildren(serviceKeysUnder),
			mcbuilder.WithPredicates(parentStateChanged)).
		Complete(r)
}

func (r *ServiceKeyReconciler) clusterClient(ctx context.Context, clusterName multicluster.ClusterName) (client.Client, error) {
	cluster, err := r.Manager.GetCluster(ctx, clusterName)
	if err != nil {
		return nil, err
	}
	return cluster.GetClient(), nil
}

func (r *ServiceKeyReconciler) setPendingCondition(
	ctx context.Context, cl client.Client, sk *operationsv1alpha1.ServiceKey, reason, message string,
) error {
	changed := meta.SetStatusCondition(&sk.Status.Conditions, metav1.Condition{
		Type:               readyType,
		Status:             metav1.ConditionFalse,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: sk.Generation,
	})
	if sk.Status.ReconciliationStatus == nil || !sk.Status.ReconciliationStatus.Success ||
		sk.Status.ReconciliationStatus.Message != message {
		now := metav1.Now()
		sk.Status.ReconciliationStatus = &shared.ReconciliationStatus{
			Success:            true,
			Message:            message,
			InternalKeyID:      backendKeyID(sk.Status.CryptoState),
			LastTransitionTime: &now,
		}
		changed = true
	}
	if sk.Status.ObservedGeneration != sk.Generation {
		sk.Status.ObservedGeneration = sk.Generation
		changed = true
	}
	if !changed {
		return nil
	}
	return cl.Status().Update(ctx, sk)
}

func (r *ServiceKeyReconciler) setFailedCondition(ctx context.Context, cl client.Client, sk *operationsv1alpha1.ServiceKey, reason, message string) {
	now := metav1.Now()
	sk.Status.ReconciliationStatus = &shared.ReconciliationStatus{
		Success:            false,
		Message:            message,
		LastTransitionTime: &now,
		Errors:             []string{reason + ": " + message},
	}
	meta.SetStatusCondition(&sk.Status.Conditions, metav1.Condition{
		Type:               readyType,
		Status:             metav1.ConditionFalse,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: sk.Generation,
	})
	sk.Status.ObservedGeneration = sk.Generation
	_ = cl.Status().Update(ctx, sk)
}
