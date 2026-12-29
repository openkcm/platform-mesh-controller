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

package operations_test

import (
	"errors"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	mcreconcile "sigs.k8s.io/multicluster-runtime/pkg/reconcile"

	operationsv1alpha1 "github.com/openkcm/platform-mesh-controller/api/operations/v1alpha1"
	"github.com/openkcm/platform-mesh-controller/api/shared"
	operations "github.com/openkcm/platform-mesh-controller/internal/controller/operations"
	"github.com/openkcm/platform-mesh-controller/internal/openkcmapi"
)

// domainKeyNamespace isolates these specs: the DomainKey singleton is scoped
// per namespace, so a dedicated one keeps parallel specs from colliding. It is
// also the account namespace here, so the registered Tenant lives in it.
const domainKeyNamespace = "domainkey-specs"

func ensureDomainKeyNamespace() {
	GinkgoHelper()
	ns := &corev1.Namespace{}
	ns.Name = domainKeyNamespace
	err := k8sClient.Create(ctx, ns)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		Expect(err).NotTo(HaveOccurred())
	}
}

// ensureRegisteredTenant mimics what the Tenant reconciler leaves behind: the
// account's Tenant carrying the backend tenant id, which the DomainKey
// reconciler reads instead of registering the tenant itself.
func ensureRegisteredTenant() {
	GinkgoHelper()
	tenant := &operationsv1alpha1.Tenant{}
	err := k8sClient.Get(ctx, types.NamespacedName{Name: testAccountName, Namespace: domainKeyNamespace}, tenant)
	if apierrors.IsNotFound(err) {
		tenant = &operationsv1alpha1.Tenant{}
		tenant.Name = testAccountName
		tenant.Namespace = domainKeyNamespace
		tenant.Annotations = map[string]string{operations.TenantIDAnnotation: testTenantID}
		Expect(k8sClient.Create(ctx, tenant)).To(Succeed())
		return
	}
	Expect(err).NotTo(HaveOccurred())
	tenant.Annotations = map[string]string{operations.TenantIDAnnotation: testTenantID}
	Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
}

var domainKeyRootCounter int

// newRootKey creates an AWSRootKey as the UI does: a plain CR with no status.
func newRootKey() *operationsv1alpha1.AWSRootKey {
	GinkgoHelper()
	domainKeyRootCounter++

	rk := &operationsv1alpha1.AWSRootKey{}
	rk.Name = fmt.Sprintf("root-%d", domainKeyRootCounter)
	rk.Namespace = domainKeyNamespace
	rk.Spec = operationsv1alpha1.AWSRootKeySpec{
		TenantNameRef: testAccountName,
		Region:        "eu-central-1",
		KeyURI:        "arn:aws:kms:eu-central-1:000000000000:key/abc",
		Auth: &operationsv1alpha1.AWSAuth{
			Method: operationsv1alpha1.AWSAuthMethodAccessKey,
			AccessKey: &operationsv1alpha1.AWSAccessKeyAuth{
				RoleARN:   "arn:aws:iam::000000000000:role/r",
				SecretRef: shared.SecretReference{Name: "awsrootkey-" + rk.Name, Namespace: domainKeyNamespace},
			},
		},
	}
	Expect(k8sClient.Create(ctx, rk)).To(Succeed())
	return rk
}

func newDomainKey(rootKeyName string) *operationsv1alpha1.DomainKey {
	GinkgoHelper()

	dk := &operationsv1alpha1.DomainKey{}
	dk.Name = "domain-key"
	dk.Namespace = domainKeyNamespace
	dk.Spec = operationsv1alpha1.DomainKeySpec{
		Type:          "Team",
		TenantNameRef: testAccountName,
	}
	if rootKeyName != "" {
		dk.Spec.PrimaryRootKeyRef = &shared.TypedReference{
			APIGroup:  operationsv1alpha1.GroupVersion.Group,
			Kind:      testAWSRootKeyKind,
			Namespace: domainKeyNamespace,
			Name:      rootKeyName,
		}
	}
	Expect(k8sClient.Create(ctx, dk)).To(Succeed())
	return dk
}

func requestActivation(dk *operationsv1alpha1.DomainKey) {
	GinkgoHelper()
	reloaded := reloadDomainKey(dk.Name)
	reloaded.Spec.Activate = true
	Expect(k8sClient.Update(ctx, reloaded)).To(Succeed())
}

func reloadDomainKey(name string) *operationsv1alpha1.DomainKey {
	GinkgoHelper()
	dk := &operationsv1alpha1.DomainKey{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: domainKeyNamespace}, dk)).To(Succeed())
	return dk
}

func drive(reconciler mcreconcile.Reconciler, obj client.Object, passes int) {
	GinkgoHelper()
	for range passes {
		_, err := reconciler.Reconcile(ctx, requestFor(obj))
		Expect(err).NotTo(HaveOccurred())
	}
}

// cleanupDomainKeyObject drops any leftover object so specs stay isolated: the
// DomainKey singleton and the account Tenant both live under one fixed name.
func cleanupDomainKeyObject(obj client.Object, name string) {
	GinkgoHelper()
	obj.SetName(name)
	obj.SetNamespace(domainKeyNamespace)
	got := obj.DeepCopyObject().(client.Object)
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), got); err != nil {
		return
	}
	got.SetFinalizers(nil)
	Expect(k8sClient.Update(ctx, got)).To(Succeed())
	Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, got))).To(Succeed())
}

var _ = Describe("DomainKeyReconciler", func() {
	var (
		backend    *testBackend
		reconciler *operations.DomainKeyReconciler
	)

	BeforeEach(func() {
		ensureLogicalCluster(testWorkspace)
		ensureDomainKeyNamespace()
		backend = &testBackend{}
		reconciler = &operations.DomainKeyReconciler{
			APIClient:        backend,
			L1Keys:           backend,
			Manager:          newTestManager(),
			AccountNamespace: domainKeyNamespace,
		}
	})

	AfterEach(func() {
		cleanupDomainKeyObject(&operationsv1alpha1.DomainKey{}, "domain-key")
		cleanupDomainKeyObject(&operationsv1alpha1.Tenant{}, testAccountName)
	})

	It("rejects a change of scope", func() {
		// given
		dk := newDomainKey("")
		reloaded := reloadDomainKey(dk.Name)
		reloaded.Spec.Scope = operationsv1alpha1.DomainKeyScopeInstance

		// when
		err := k8sClient.Update(ctx, reloaded)

		// then
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		Expect(err).To(MatchError(ContainSubstring("scope is immutable")))
	})

	It("adds the finalizer before touching the backend", func() {
		ensureRegisteredTenant()
		root := newRootKey()
		dk := newDomainKey(root.Name)

		_, err := reconciler.Reconcile(ctx, requestFor(dk))
		Expect(err).NotTo(HaveOccurred())

		Expect(backend.createKeyCalls).To(BeEmpty(), "the backend must not be called before the finalizer is persisted")
		Expect(reloadDomainKey(dk.Name).Finalizers).To(ContainElement(testDomainKeyFinalizer))
	})

	It("registers its own L1 and the L2 under it, and stays inactive while the L1 has no provider", func() {
		ensureRegisteredTenant()
		root := newRootKey()
		dk := newDomainKey(root.Name)

		drive(reconciler, dk, 4)

		labels := map[string]string{
			"operations.openkcm.io/account":   testAccountName,
			"operations.openkcm.io/namespace": dk.Namespace,
		}
		Expect(backend.createRootKeyCalls).To(ConsistOf(openkcmapi.CreateRootKeyRequest{
			TenantID: testTenantID,
			Name:     operations.DomainKeyOpenKCMName(dk) + ".l1",
			Labels:   labels,
		}))
		Expect(backend.createKeyCalls).To(ConsistOf(openkcmapi.CreateKeyRequest{
			TenantID: testTenantID,
			Kind:     "L2",
			Name:     operations.DomainKeyOpenKCMName(dk),
			ParentID: testL1KeyID,
			Labels:   labels,
		}))
		Expect(backend.activateKeyCalls).To(BeEmpty())

		reloaded := reloadDomainKey(dk.Name)
		Expect(reloaded.Status.L1KeyID).To(Equal(testL1KeyID))
		Expect(reloaded.Status.CryptoState.ID).To(Equal(testKeyID))
		Expect(reloaded.Status.CryptoState.LifecycleState).To(Equal(shared.LifecyclePreActive))
		ready := meta.FindStatusCondition(reloaded.Status.Conditions, operations.ReadyType)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal("Unconfigured"))
	})

	It("activates the L2 once asked and its L1 is active", func() {
		ensureRegisteredTenant()
		backend.l1Lifecycle = shared.LifecycleActive
		dk := newDomainKey("")
		requestActivation(dk)

		drive(reconciler, dk, 4)

		Expect(backend.activateKeyCalls).To(ConsistOf(testKeyID))
		Expect(reloadDomainKey(dk.Name).Status.CryptoState.LifecycleState).To(Equal(shared.LifecycleActive))
	})

	It("waits for the tenant to be registered before creating a key", func() {
		root := newRootKey()
		dk := newDomainKey(root.Name)

		drive(reconciler, dk, 3)

		Expect(backend.createKeyCalls).To(BeEmpty(),
			"without a registered tenant there is nothing to hang the key on")
		ready := meta.FindStatusCondition(reloadDomainKey(dk.Name).Status.Conditions, operations.ReadyType)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
	})

	It("waits while the linked root key does not exist", func() {
		ensureRegisteredTenant()
		dk := newDomainKey("missing-root")

		drive(reconciler, dk, 3)

		Expect(backend.createKeyCalls).To(BeEmpty())
		ready := meta.FindStatusCondition(reloadDomainKey(dk.Name).Status.Conditions, operations.ReadyType)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal("RootKeyResolutionFailed"))
	})

	It("keeps the finalizer and reports DeleteFailed when the backend cannot delete the key", func() {
		// given
		ensureRegisteredTenant()
		dk := newDomainKey("")
		drive(reconciler, dk, 4)
		Expect(reloadDomainKey(dk.Name).Status.CryptoState.ID).NotTo(BeEmpty())
		backend.deleteKeyErr = errors.New("backend unavailable")

		// when
		Expect(k8sClient.Delete(ctx, reloadDomainKey(dk.Name))).To(Succeed())
		_, err := reconciler.Reconcile(ctx, requestFor(dk))

		// then
		Expect(err).To(HaveOccurred())
		reloaded := reloadDomainKey(dk.Name)
		Expect(reloaded.Finalizers).NotTo(BeEmpty())
		ready := meta.FindStatusCondition(reloaded.Status.Conditions, operations.ReadyType)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal("DeleteFailed"))
	})
})
