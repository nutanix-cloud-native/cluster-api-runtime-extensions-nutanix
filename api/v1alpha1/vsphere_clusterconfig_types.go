// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

// VSphereCredentials names the Secret that holds the vCenter username and password.
// The Secret lives in the Cluster's namespace and has keys "username" and "password".
type VSphereCredentials struct {
	// SecretRef is the CAPV identity Secret.
	// +kubebuilder:validation:Required
	SecretRef LocalObjectReference `json:"secretRef"`
}

// VSphereSpec is the vCenter connection for a cluster.
type VSphereSpec struct {
	// ControlPlaneEndpoint is the Kubernetes API endpoint.
	// With virtualIP set, CAREN installs kube-vip. Without it, an external load balancer must serve the endpoint.
	// +kubebuilder:validation:Required
	ControlPlaneEndpoint ControlPlaneEndpointSpec `json:"controlPlaneEndpoint"`

	// Server is the vCenter address. It is a lowercase DNS name or an IPv4 address, without a scheme, port, or path.
	// The OpenAPI hostname format is not used: the pinned kube-openapi pattern rejects dotted IPv4 addresses.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="(isIP(self) && ip(self).family() == 4) || (!isIP(self) && !self.matches('^[0-9.]+$') && self.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$'))",message="server must be a lowercase DNS name or an IPv4 address, without scheme, port or path"
	Server string `json:"server"`

	// Thumbprint is the colon-separated SHA-1 checksum of the vCenter certificate.
	// When it is empty, CAPV and the CPI skip TLS verification.
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MaxLength=95
	// +kubebuilder:validation:Pattern=`^([0-9A-Fa-f]{2}:)+[0-9A-Fa-f]{2}$`
	Thumbprint string `json:"thumbprint,omitempty"`

	// Credentials cannot be changed after creation. Rotate them by updating the Secret's contents.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="credentials cannot be changed after cluster creation"
	Credentials VSphereCredentials `json:"credentials"`
}
