// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"fmt"

	"minzo.dev/minzo/internal/protocol"
)

// The cloud connection providers (design/cloud-tasks-plan.md, D1). One cloud connection kind is
// told apart by its provider column, chosen once when the connection is made and never sniffed
// from the credentials or a YAML input (D8).
const (
	AWS   = "aws"
	Azure = "azure"
	OCI   = "oci"
)

// CloudProviderInfo names and describes a cloud provider for the pickers. Plain-text labels, no
// vendor logos (D9); the web UI holds no provider names of its own.
type CloudProviderInfo struct{ Name, Label, Description string }

// CloudProviders lists every supported provider in menu order.
var CloudProviders = []CloudProviderInfo{
	{AWS, "AWS", "Amazon Web Services, with access keys, a role to assume, or the agent's instance credentials."},
	{Azure, "Azure", "Microsoft Azure, with a service principal, or the agent's managed identity."},
	{OCI, "OCI", "Oracle Cloud Infrastructure, with an API-key user, or the agent's instance principal."},
}

// CheckCloudProvider reports whether provider is one this build supports. The database constraint
// enforces the same set; this is the boundary check that gives a clear message. CloudProviders is
// the single list, so the enum lives in one place.
func CheckCloudProvider(provider string) bool {
	for _, p := range CloudProviders {
		if p.Name == provider {
			return true
		}
	}
	return false
}

// Which credential fields each provider owns, for the cross-provider contamination check: a cloud
// connection carries at most one provider's fields.
func awsSet(a protocol.CloudAuth) bool {
	return a.AccessKeyID != "" || a.SecretAccessKey != "" || a.SessionToken != "" || a.RoleARN != "" || a.ExternalID != ""
}
func azureSet(a protocol.CloudAuth) bool {
	return a.TenantID != "" || a.ClientID != "" || a.ClientSecret != "" || a.SubscriptionID != ""
}
func ociSet(a protocol.CloudAuth) bool {
	return a.UserOCID != "" || a.TenancyOCID != "" || a.Fingerprint != "" || a.PrivateKey != ""
}

// cloudShapes describes, per provider, the auth it takes, for the error message.
var cloudShapes = map[string]string{
	AWS:   "accessKeyId and secretAccessKey, or roleArn, or ambient, and no other provider's fields",
	Azure: "tenantId, clientId and clientSecret, or ambient, and no other provider's fields",
	OCI:   "userOcid, tenancyOcid, fingerprint and privateKey, or ambient, and no other provider's fields",
}

// CheckCloudAuth reports whether a has the shape provider takes (design D2). The provider comes
// from the connection row, never from a, so a credential of one provider can never be read as
// another's. subscriptionId (Azure) and externalId (AWS, only with roleArn) are scope fields, not
// credentials.
func CheckCloudAuth(provider string, a protocol.CloudAuth) error {
	var ok bool
	switch provider {
	case AWS:
		if !azureSet(a) && !ociSet(a) && (a.ExternalID == "" || a.RoleARN != "") {
			static := a.AccessKeyID != "" && a.SecretAccessKey != ""
			role := a.AccessKeyID == "" && a.SecretAccessKey == "" && a.SessionToken == "" && a.RoleARN != ""
			ambient := a.Ambient && !awsSet(a)
			ok = !a.Ambient && (static || role) || ambient
		}
	case Azure:
		if !awsSet(a) && !ociSet(a) {
			sp := a.TenantID != "" && a.ClientID != "" && a.ClientSecret != ""
			ambient := a.Ambient && a.TenantID == "" && a.ClientID == "" && a.ClientSecret == ""
			ok = !a.Ambient && sp || ambient
		}
	case OCI:
		if !awsSet(a) && !azureSet(a) {
			key := a.UserOCID != "" && a.TenancyOCID != "" && a.Fingerprint != "" && a.PrivateKey != ""
			ambient := a.Ambient && !ociSet(a)
			ok = !a.Ambient && key || ambient
		}
	default:
		return fmt.Errorf("unknown cloud provider %q", provider)
	}
	if !ok {
		return fmt.Errorf("auth of an %s cloud connection must be %s", provider, cloudShapes[provider])
	}
	return nil
}
