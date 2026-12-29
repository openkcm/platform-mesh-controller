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
	"testing"

	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"

	operationsv1alpha1 "github.com/openkcm/platform-mesh-controller/api/operations/v1alpha1"
	"github.com/openkcm/platform-mesh-controller/api/shared"
	operations "github.com/openkcm/platform-mesh-controller/internal/controller/operations"
)

func TestParentStateChanged(t *testing.T) {
	preActive := &shared.CryptoState{ID: testKeyID, LifecycleState: shared.LifecyclePreActive}
	active := &shared.CryptoState{ID: testKeyID, LifecycleState: shared.LifecycleActive}
	domainKey := func(state *shared.CryptoState, conditions ...metav1.Condition) client.Object {
		return &operationsv1alpha1.DomainKey{
			Status: operationsv1alpha1.DomainKeyStatus{CryptoState: state, Conditions: conditions},
		}
	}
	serviceKey := func(state *shared.CryptoState) client.Object {
		return &operationsv1alpha1.ServiceKey{Status: operationsv1alpha1.ServiceKeyStatus{CryptoState: state}}
	}
	tests := map[string]struct {
		before, after client.Object
		wakes         bool
	}{
		"domain key only reports a condition": {
			domainKey(preActive), domainKey(preActive, metav1.Condition{Type: operations.ReadyType}), false,
		},
		"domain key is registered": {domainKey(nil), domainKey(preActive), true},
		"domain key is activated":  {domainKey(preActive), domainKey(active), true},
		"service key is unchanged": {serviceKey(active), serviceKey(active), false},
		"service key is activated": {serviceKey(preActive), serviceKey(active), true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// when
			wakes := operations.ParentStateChanged.Update(event.UpdateEvent{ObjectOld: tt.before, ObjectNew: tt.after})

			// then
			assert.Equal(t, tt.wakes, wakes)
		})
	}
}
