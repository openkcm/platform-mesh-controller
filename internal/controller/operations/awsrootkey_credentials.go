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
	"errors"
	"fmt"
	"maps"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	operationsv1alpha1 "github.com/openkcm/platform-mesh-controller/api/operations/v1alpha1"
)

const (
	awsCredentialsSecretPrefix = "awsrootkey-"
	rootKeyCredentialsLabel    = "openkcm.io/root-key-credentials"
	awsAccessKeyIDEntry        = "accessKeyId"
	awsSecretAccessKeyEntry    = "secretAccessKey"
	awsClientIDEntry           = "clientId"
	awsClientSecretEntry       = "clientSecret"
)

const (
	reasonCredentialsPending   = "CredentialsPending"
	reasonCredentialsInvalid   = "CredentialsInvalid"
	reasonCredentialsForbidden = "CredentialsForbidden"
)

var errAWSCredentialsInvalid = errors.New("invalid AWS credentials Secret")

// awsCredentials holds the secret values of a root key, keyed like the auth of the backend request.
type awsCredentials map[string]string

func (awsCredentials) String() string   { return "awsCredentials{redacted}" }
func (awsCredentials) GoString() string { return "awsCredentials{redacted}" }

func awsCredentialsSecretName(rk *operationsv1alpha1.AWSRootKey) string {
	return awsCredentialsSecretPrefix + rk.Name
}

func awsCredentialsFromSecret(
	rk *operationsv1alpha1.AWSRootKey, s *corev1.Secret, entries map[string]string,
) (awsCredentials, error) {
	if expectedName := awsCredentialsSecretName(rk); s.Name != expectedName || s.Namespace != rk.Namespace {
		return nil, fmt.Errorf("%w: %s/%s is not %s/%s",
			errAWSCredentialsInvalid, s.Namespace, s.Name, rk.Namespace, expectedName)
	}
	if s.Labels[rootKeyCredentialsLabel] != "true" {
		return nil, fmt.Errorf("%w: %s/%s lacks the label %s=true",
			errAWSCredentialsInvalid, s.Namespace, s.Name, rootKeyCredentialsLabel)
	}
	if !isSecretOwnedByAWSRootKey(s, rk) {
		return nil, fmt.Errorf("%w: %s/%s is not owned by AWSRootKey %s (uid %s)",
			errAWSCredentialsInvalid, s.Namespace, s.Name, rk.Name, rk.UID)
	}
	credentials := awsCredentials{}
	for _, entry := range slices.Sorted(maps.Keys(entries)) {
		value := string(s.Data[entry])
		if value == "" {
			return nil, fmt.Errorf("%w: %s/%s has no %s", errAWSCredentialsInvalid, s.Namespace, s.Name, entry)
		}
		credentials[entries[entry]] = value
	}
	return credentials, nil
}

func isSecretOwnedByAWSRootKey(s *corev1.Secret, rk *operationsv1alpha1.AWSRootKey) bool {
	for _, ref := range s.OwnerReferences {
		if ref.Kind == awsRootKeyKind && ref.UID == rk.UID {
			return true
		}
	}
	return false
}

func readAWSCredentials(
	ctx context.Context, reader client.Reader, rk *operationsv1alpha1.AWSRootKey, entries map[string]string,
) (awsCredentials, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: rk.Namespace, Name: awsCredentialsSecretName(rk)}
	if err := reader.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("secret %s not found, or it lacks the label %s=true: %w",
				key.Name, rootKeyCredentialsLabel, err)
		}
		return nil, err
	}
	return awsCredentialsFromSecret(rk, secret, entries)
}

func awsCredentialsFailureReason(err error) string {
	switch {
	case apierrors.IsNotFound(err):
		return reasonCredentialsPending
	case apierrors.IsForbidden(err):
		return reasonCredentialsForbidden
	case errors.Is(err, errAWSCredentialsInvalid):
		return reasonCredentialsInvalid
	}
	return ""
}
