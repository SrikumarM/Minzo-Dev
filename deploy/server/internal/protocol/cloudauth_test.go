// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"reflect"
	"testing"
)

// TestCloudSecretsCoverage guards design risk #1: a secret field added to CloudAuth and left out of
// CloudSecrets leaks into build logs. Every string field must be classified as either secret (and
// then returned by CloudSecrets) or non-secret (and then not). Adding a field fails this test until
// it is placed in one set.
func TestCloudSecretsCoverage(t *testing.T) {
	secret := map[string]bool{"SecretAccessKey": true, "SessionToken": true, "ClientSecret": true, "PrivateKey": true}
	nonSecret := map[string]bool{"AccessKeyID": true, "RoleARN": true, "ExternalID": true, "TenantID": true,
		"ClientID": true, "SubscriptionID": true, "UserOCID": true, "TenancyOCID": true, "Fingerprint": true}

	var a CloudAuth
	v := reflect.ValueOf(&a).Elem()
	tp := v.Type()
	for i := 0; i < tp.NumField(); i++ {
		f := tp.Field(i)
		switch f.Type.Kind() {
		case reflect.String:
			v.Field(i).SetString(f.Name) // set each field to its own name so CloudSecrets reveals which are masked
			if !secret[f.Name] && !nonSecret[f.Name] {
				t.Errorf("CloudAuth field %s is unclassified: add it to secret or nonSecret, and to CloudSecrets if it is a credential", f.Name)
			}
		case reflect.Bool:
			// Ambient carries no value to mask.
		default:
			t.Errorf("CloudAuth field %s has unexpected kind %s; classify it for masking", f.Name, f.Type.Kind())
		}
	}

	got := map[string]bool{}
	for _, s := range a.CloudSecrets() {
		got[s] = true
	}
	for name := range secret {
		if !got[name] {
			t.Errorf("CloudSecrets does not mask secret field %s", name)
		}
	}
	for name := range nonSecret {
		if got[name] {
			t.Errorf("CloudSecrets masks non-secret field %s", name)
		}
	}
}
