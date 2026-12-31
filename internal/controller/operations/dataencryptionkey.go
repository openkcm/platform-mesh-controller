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
	dataEncryptionKeyFinalizer  = "operations.openkcm.io/dataencryptionkey-cleanup"
	dataEncryptionKeyNamePrefix = "dataencryptionkey:"
)

// DataEncryptionKeyReconciler reconciles a DataEncryptionKey (L4). It
// registers the key as soon as its parent ServiceKey is registered, and
// activates it once that ServiceKey is Active.
type DataEncryptionKeyReconciler struct {
	APIClient        DataEncryptionKeyBackend
	Manager          mcmanager.Manager
	AccountNamespace string
}

// +kubebuilder:rbac:groups=operations.openkcm.io,resources=dataencryptionkeys,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=dataencryptionkeys/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=dataencryptionkeys/finalizers,verbs=update
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=servicekeys,verbs=get;list;watch
// +kubebuilder:rbac:groups=operations.openkcm.io,resources=tenants,verbs=get

func (r *DataEncryptionKeyReconciler) Reconcile(ctx context.Context, req mcreconcile.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx).WithValues("cluster", req.ClusterName)

	cl, err := r.clusterClient(ctx, req.ClusterName)
	if err != nil {
		return ctrl.Result{}, err
	}

	dek := &operationsv1alpha1.DataEncryptionKey{}
	if err := cl.Get(ctx, req.NamespacedName, dek); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !dek.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, cl, dek)
	}

	if controllerutil.AddFinalizer(dek, dataEncryptionKeyFinalizer) {
		if err := cl.Update(ctx, dek); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	// Resolve the parent ServiceKey by name (sibling in same workspace).
	// Fetched up-front because the child≤parent invariant clamps the
	// effective desired lifecycle by the parent's actual state.
	sk := &operationsv1alpha1.ServiceKey{}
	skName := types.NamespacedName{Namespace: req.Namespace, Name: dek.Spec.ServiceKeyRef}
	if err := cl.Get(ctx, skName, sk); err != nil {
		logger.Info("Referenced ServiceKey not found, will retry", "serviceKey", dek.Spec.ServiceKeyRef)
		r.setFailed(ctx, cl, dek, "ServiceKeyNotFound",
			fmt.Sprintf("Referenced ServiceKey %q not found: %v", dek.Spec.ServiceKeyRef, err))
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}

	serviceKeyState := shared.LifecycleState("")
	if sk.Status.CryptoState != nil {
		serviceKeyState = sk.Status.CryptoState.LifecycleState
	}

	dataEncryptionKeyState := shared.LifecycleState("")
	if dek.Status.CryptoState != nil {
		dataEncryptionKeyState = dek.Status.CryptoState.LifecycleState
	}
	effectiveDesired := effectiveDesiredLifecycle(dek.Spec.Lifecycle, serviceKeyState, dataEncryptionKeyState)
	desired := desiredLifecycleState(effectiveDesired)
	if dek.Status.CryptoState != nil &&
		dek.Status.CryptoState.LifecycleState == desired &&
		dek.Status.ObservedGeneration == dek.Generation {
		return ctrl.Result{}, nil
	}

	if !hasKeyID(dek.Status.CryptoState) {
		if !hasKeyID(sk.Status.CryptoState) {
			return ctrl.Result{}, r.setPendingCondition(ctx, cl, dek, reasonServiceKeyNotActive,
				fmt.Sprintf("Waiting for ServiceKey %q to be registered in the backend", sk.Name))
		}
		return r.createDataEncryptionKey(ctx, cl, dek, sk)
	}

	resp, err := r.APIClient.GetDEK(ctx, dek.Status.CryptoState.ID)
	if err != nil {
		return ctrl.Result{}, err
	}
	switch resp.ProcessingState {
	case processingStateReady:
	case processingStateFailed:
		r.setFailed(ctx, cl, dek, reasonKeyProcessingFailed,
			"The backend failed to process the DataEncryptionKey; see its log.")
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	default:
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}
	if resp.LifecycleState != "" {
		dek.Status.CryptoState.LifecycleState = shared.LifecycleState(resp.LifecycleState)
	}

	if waitsForParent(dek.Status.CryptoState.LifecycleState, dek.Spec.Lifecycle, serviceKeyState) {
		return ctrl.Result{}, r.setPendingCondition(ctx, cl, dek, reasonServiceKeyNotActive,
			fmt.Sprintf("Registered in the backend; activated once ServiceKey %q is Active", sk.Name))
	}

	version := resp.Version
	if dek.Status.CryptoState.LifecycleState == shared.LifecyclePreActive && desired == shared.LifecycleActive {
		activateResp, err := r.APIClient.ActivateKey(ctx, dek.Status.CryptoState.ID)
		if err != nil {
			return ctrl.Result{}, err
		}
		if !activationDone(activateResp) {
			return ctrl.Result{RequeueAfter: pollInterval}, r.setPendingCondition(ctx, cl, dek, reasonActivating,
				"Activation requested; waiting for the backend to generate the key material and store it.")
		}
		dek.Status.CryptoState.LifecycleState = shared.LifecycleState(activateResp.LifecycleState)
		version = activateResp.Version
	}

	// Lifecycle reconcile (Active ⇄ Suspended). DEK has no downstream
	// dependents so there is nothing to cascade further. Effective desired
	// is clamped by parent SK above.
	newState, transitioned, err := reconcileLifecycle(
		ctx, r.APIClient, dek.Status.CryptoState.ID,
		dek.Status.CryptoState.LifecycleState, effectiveDesired,
	)
	if err != nil {
		r.setFailed(ctx, cl, dek, "LifecycleTransitionFailed", err.Error())
		return ctrl.Result{}, err
	}
	if transitioned {
		now := metav1.Now()
		dek.Status.CryptoState.LifecycleState = newState
		dek.Status.CryptoState.LastRotatedAt = &now
	}
	switch dek.Status.CryptoState.LifecycleState {
	case shared.LifecycleActive:
		if dataEncryptionKeyState == shared.LifecyclePreActive {
			logger.Info("DataEncryptionKey activated", "dekID", dek.Status.CryptoState.ID)
			recordDataEncryptionKeyActivation(dek, version)
		}
		meta.SetStatusCondition(&dek.Status.Conditions, metav1.Condition{
			Type:               readyType,
			Status:             metav1.ConditionTrue,
			Reason:             reasonKeyMaterialBound,
			Message:            "DataEncryptionKey activated",
			ObservedGeneration: dek.Generation,
		})
		meta.SetStatusCondition(&dek.Status.Conditions, metav1.Condition{
			Type:               providerSyncedType,
			Status:             metav1.ConditionTrue,
			Reason:             reasonSyncSuccessful,
			Message:            "Metadata fully replicated.",
			ObservedGeneration: dek.Generation,
		})
	case shared.LifecycleSuspended:
		meta.SetStatusCondition(&dek.Status.Conditions, metav1.Condition{
			Type:               readyType,
			Status:             metav1.ConditionFalse,
			Reason:             reasonSuspended,
			Message:            "DEK suspended per spec.lifecycle.",
			ObservedGeneration: dek.Generation,
		})
	}
	dek.Status.ObservedGeneration = dek.Generation
	if err := cl.Status().Update(ctx, dek); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func recordDataEncryptionKeyActivation(dek *operationsv1alpha1.DataEncryptionKey, version int32) {
	now := metav1.Now()
	dek.Status.CryptoState.Version = version
	dek.Status.CryptoState.LastRotatedAt = &now
	dek.Status.ReconciliationStatus = &shared.ReconciliationStatus{
		Success:            true,
		Message:            "Data Encryption Key generated natively.",
		InternalKeyID:      dek.Status.CryptoState.ID,
		LastTransitionTime: &now,
	}
}

func (r *DataEncryptionKeyReconciler) createDataEncryptionKey(
	ctx context.Context,
	cl client.Client,
	dek *operationsv1alpha1.DataEncryptionKey,
	sk *operationsv1alpha1.ServiceKey,
) (ctrl.Result, error) {
	account, err := resolveAccount(ctx, cl, r.AccountNamespace)
	if err != nil {
		r.setFailed(ctx, cl, dek, "TenantResolutionFailed", err.Error())
		return ctrl.Result{}, err
	}
	tenantID, err := resolveTenantID(ctx, cl, account)
	if err != nil {
		r.setFailed(ctx, cl, dek, "TenantResolutionFailed", err.Error())
		return ctrl.Result{}, err
	}
	if tenantID == "" {
		r.setFailed(ctx, cl, dek, "AwaitingTenant", "Tenant is not registered in the backend yet; waiting.")
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	}

	var attrs map[string]string
	if dek.Spec.KMIP != nil {
		attrs = dek.Spec.KMIP.Attributes
	}
	resp, err := r.APIClient.CreateDEK(ctx, openkcmapi.CreateDEKRequest{
		TenantID:       tenantID,
		ServiceKeyID:   sk.Status.CryptoState.ID,
		Name:           dataEncryptionKeyOpenKCMName(dek),
		KMIPAttributes: attrs,
		Labels:         kryptonKeyLabels(account, dek.Namespace),
	})
	if err != nil {
		r.setFailed(ctx, cl, dek, "DEKCreateFailed", err.Error())
		return ctrl.Result{}, err
	}

	now := metav1.Now()
	dek.Status.CryptoState = &shared.CryptoState{
		ID:             resp.ID,
		LifecycleState: shared.LifecyclePreActive,
	}
	dek.Status.OperationID = resp.ID
	dek.Status.ReconciliationStatus = &shared.ReconciliationStatus{
		Success:            true,
		Message:            "DEK created in OpenKCM; awaiting activation.",
		InternalKeyID:      resp.ID,
		LastTransitionTime: &now,
	}
	meta.SetStatusCondition(&dek.Status.Conditions, metav1.Condition{
		Type:               readyType,
		Status:             metav1.ConditionFalse,
		Reason:             reasonProcess,
		Message:            "DEK created, awaiting activation",
		ObservedGeneration: dek.Generation,
	})
	dek.Status.ObservedGeneration = dek.Generation
	if err := cl.Status().Update(ctx, dek); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: pollInterval}, nil
}

func dataEncryptionKeyOpenKCMName(dek *operationsv1alpha1.DataEncryptionKey) string {
	return dataEncryptionKeyNamePrefix + dek.Namespace + "." + dek.Name
}

func (r *DataEncryptionKeyReconciler) handleDeletion(ctx context.Context, cl client.Client, dek *operationsv1alpha1.DataEncryptionKey) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	if !controllerutil.ContainsFinalizer(dek, dataEncryptionKeyFinalizer) {
		return ctrl.Result{}, nil
	}
	if dek.Status.CryptoState != nil && dek.Status.CryptoState.ID != "" {
		if err := r.APIClient.DeleteDEK(ctx, dek.Status.CryptoState.ID); err != nil {
			logger.Error(err, "Failed to delete DEK in OpenKCM; will retry", "dekID", dek.Status.CryptoState.ID)
			r.setFailed(ctx, cl, dek, reasonDeleteFailed, "Deleting the DEK in OpenKCM failed: "+err.Error())
			return ctrl.Result{}, err
		}
	}
	controllerutil.RemoveFinalizer(dek, dataEncryptionKeyFinalizer)
	if err := cl.Update(ctx, dek); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *DataEncryptionKeyReconciler) setPendingCondition(
	ctx context.Context, cl client.Client, dek *operationsv1alpha1.DataEncryptionKey, reason, message string,
) error {
	changed := meta.SetStatusCondition(&dek.Status.Conditions, metav1.Condition{
		Type:               readyType,
		Status:             metav1.ConditionFalse,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: dek.Generation,
	})
	if dek.Status.ReconciliationStatus == nil || !dek.Status.ReconciliationStatus.Success ||
		dek.Status.ReconciliationStatus.Message != message {
		now := metav1.Now()
		dek.Status.ReconciliationStatus = &shared.ReconciliationStatus{
			Success:            true,
			Message:            message,
			InternalKeyID:      backendKeyID(dek.Status.CryptoState),
			LastTransitionTime: &now,
		}
		changed = true
	}
	if dek.Status.ObservedGeneration != dek.Generation {
		dek.Status.ObservedGeneration = dek.Generation
		changed = true
	}
	if !changed {
		return nil
	}
	return cl.Status().Update(ctx, dek)
}

func (r *DataEncryptionKeyReconciler) setFailed(ctx context.Context, cl client.Client, dek *operationsv1alpha1.DataEncryptionKey, reason, message string) {
	now := metav1.Now()
	dek.Status.ReconciliationStatus = &shared.ReconciliationStatus{
		Success:            false,
		Message:            message,
		LastTransitionTime: &now,
		Errors:             []string{reason + ": " + message},
	}
	meta.SetStatusCondition(&dek.Status.Conditions, metav1.Condition{
		Type:               readyType,
		Status:             metav1.ConditionFalse,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: dek.Generation,
	})
	dek.Status.ObservedGeneration = dek.Generation
	_ = cl.Status().Update(ctx, dek)
}

func (r *DataEncryptionKeyReconciler) SetupWithManager(mgr mcmanager.Manager) error {
	r.Manager = mgr
	return mcbuilder.ControllerManagedBy(mgr).
		Named("operations-dataencryptionkey").
		For(&operationsv1alpha1.DataEncryptionKey{}).
		Watches(&operationsv1alpha1.ServiceKey{}, enqueueChildren(dataEncryptionKeysUnder),
			mcbuilder.WithPredicates(parentStateChanged)).
		Complete(r)
}

func (r *DataEncryptionKeyReconciler) clusterClient(ctx context.Context, clusterName multicluster.ClusterName) (client.Client, error) {
	cluster, err := r.Manager.GetCluster(ctx, clusterName)
	if err != nil {
		return nil, err
	}
	return cluster.GetClient(), nil
}
