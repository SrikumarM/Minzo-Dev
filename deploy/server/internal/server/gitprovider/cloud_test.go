// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"testing"

	"minzo.dev/minzo/internal/protocol"
)

func TestCheckCloudProvider(t *testing.T) {
	for p, ok := range map[string]bool{"aws": true, "azure": true, "oci": true, "": false, "gcp": false, "AWS": false} {
		if CheckCloudProvider(p) != ok {
			t.Errorf("CheckCloudProvider(%q) = %v, want %v", p, !ok, ok)
		}
	}
}

func TestCheckCloudAuth(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		auth     protocol.CloudAuth
		ok       bool
	}{
		// aws
		{"aws keys", AWS, protocol.CloudAuth{AccessKeyID: "AKIA", SecretAccessKey: "s"}, true},
		{"aws keys with session", AWS, protocol.CloudAuth{AccessKeyID: "AKIA", SecretAccessKey: "s", SessionToken: "t"}, true},
		{"aws role only", AWS, protocol.CloudAuth{RoleARN: "arn:aws:iam::1:role/x"}, true},
		{"aws role with external id", AWS, protocol.CloudAuth{RoleARN: "arn:aws:iam::1:role/x", ExternalID: "e"}, true},
		{"aws external id without role", AWS, protocol.CloudAuth{AccessKeyID: "AKIA", SecretAccessKey: "s", ExternalID: "e"}, false},
		{"aws key without secret", AWS, protocol.CloudAuth{AccessKeyID: "AKIA"}, false},
		{"aws ambient", AWS, protocol.CloudAuth{Ambient: true}, true},
		{"aws ambient with keys", AWS, protocol.CloudAuth{Ambient: true, AccessKeyID: "AKIA", SecretAccessKey: "s"}, false},
		{"aws empty", AWS, protocol.CloudAuth{}, false},
		{"aws with azure field", AWS, protocol.CloudAuth{AccessKeyID: "AKIA", SecretAccessKey: "s", TenantID: "t"}, false},
		// azure
		{"azure sp", Azure, protocol.CloudAuth{TenantID: "t", ClientID: "c", ClientSecret: "s"}, true},
		{"azure sp with subscription", Azure, protocol.CloudAuth{TenantID: "t", ClientID: "c", ClientSecret: "s", SubscriptionID: "sub"}, true},
		{"azure missing secret", Azure, protocol.CloudAuth{TenantID: "t", ClientID: "c"}, false},
		{"azure ambient", Azure, protocol.CloudAuth{Ambient: true}, true},
		{"azure ambient with subscription", Azure, protocol.CloudAuth{Ambient: true, SubscriptionID: "sub"}, true},
		{"azure ambient with secret", Azure, protocol.CloudAuth{Ambient: true, TenantID: "t", ClientID: "c", ClientSecret: "s"}, false},
		{"azure with oci field", Azure, protocol.CloudAuth{TenantID: "t", ClientID: "c", ClientSecret: "s", UserOCID: "u"}, false},
		{"azure empty", Azure, protocol.CloudAuth{}, false},
		// oci
		{"oci key", OCI, protocol.CloudAuth{UserOCID: "u", TenancyOCID: "t", Fingerprint: "f", PrivateKey: "k"}, true},
		{"oci missing fingerprint", OCI, protocol.CloudAuth{UserOCID: "u", TenancyOCID: "t", PrivateKey: "k"}, false},
		{"oci ambient", OCI, protocol.CloudAuth{Ambient: true}, true},
		{"oci with aws field", OCI, protocol.CloudAuth{UserOCID: "u", TenancyOCID: "t", Fingerprint: "f", PrivateKey: "k", AccessKeyID: "AKIA"}, false},
		{"oci empty", OCI, protocol.CloudAuth{}, false},
		// unknown provider
		{"unknown", "gcp", protocol.CloudAuth{Ambient: true}, false},
	}
	for _, tt := range tests {
		if err := CheckCloudAuth(tt.provider, tt.auth); (err == nil) != tt.ok {
			t.Errorf("%s: CheckCloudAuth(%q, %+v) = %v, want ok %v", tt.name, tt.provider, tt.auth, err, tt.ok)
		}
	}
}
