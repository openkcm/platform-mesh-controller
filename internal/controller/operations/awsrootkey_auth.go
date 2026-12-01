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
	"fmt"

	operationsv1alpha1 "github.com/openkcm/platform-mesh-controller/api/operations/v1alpha1"
	"github.com/openkcm/platform-mesh-controller/internal/openkcmapi"
)

type awsAuth interface {
	// secretEntries maps each Secret entry the method needs to its auth key in the backend request.
	secretEntries() map[string]string
	requestConfig() map[string]string
}

type accessKeyAuth struct {
	spec *operationsv1alpha1.AWSAccessKeyAuth
}

func (accessKeyAuth) secretEntries() map[string]string {
	return map[string]string{
		awsAccessKeyIDEntry:     openkcmapi.AWSAuthAccessKeyID,
		awsSecretAccessKeyEntry: openkcmapi.AWSAuthSecretAccessKey,
	}
}

func (a accessKeyAuth) requestConfig() map[string]string {
	return map[string]string{openkcmapi.AWSConfigRoleARN: a.spec.RoleARN}
}

type webIdentityAuth struct {
	spec *operationsv1alpha1.AWSWebIdentityAuth
}

func (webIdentityAuth) secretEntries() map[string]string {
	return map[string]string{
		awsClientIDEntry:     openkcmapi.AWSAuthClientID,
		awsClientSecretEntry: openkcmapi.AWSAuthClientSecret,
	}
}

func (w webIdentityAuth) requestConfig() map[string]string {
	config := map[string]string{
		openkcmapi.AWSConfigRoleARN:       w.spec.RoleARN,
		openkcmapi.AWSConfigTokenEndpoint: w.spec.TokenEndpoint,
	}
	if w.spec.Scope != "" {
		config[openkcmapi.AWSConfigScope] = w.spec.Scope
	}
	if w.spec.Audience != "" {
		config[openkcmapi.AWSConfigAudience] = w.spec.Audience
	}
	return config
}

func awsAuthOf(rk *operationsv1alpha1.AWSRootKey) (awsAuth, error) {
	auth := rk.Spec.Auth
	switch {
	case auth == nil:
		return nil, fmt.Errorf("AWSRootKey %s has no auth", rk.Name)
	case auth.Method == operationsv1alpha1.AWSAuthMethodAccessKey && auth.AccessKey != nil:
		return accessKeyAuth{spec: auth.AccessKey}, nil
	case auth.Method == operationsv1alpha1.AWSAuthMethodWebIdentity && auth.WebIdentity != nil:
		return webIdentityAuth{spec: auth.WebIdentity}, nil
	}
	return nil, fmt.Errorf("AWSRootKey %s has no settings for the auth method %q", rk.Name, auth.Method)
}
