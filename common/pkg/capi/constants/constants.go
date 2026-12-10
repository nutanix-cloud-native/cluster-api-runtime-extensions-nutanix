// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// Package constants holds well-known Cluster API values shared across CAREN.
package constants

// Provider is the infrastructure provider of a Cluster, from its cluster.x-k8s.io/provider label.
type Provider string

const (
	ProviderNutanix   Provider = "nutanix"
	ProviderHostAgent Provider = "host-agent"
	ProviderAWS       Provider = "aws"
	ProviderEKS       Provider = "eks"
	ProviderDocker    Provider = "docker"

	// ProviderUnknown is a provider label value that CAREN does not recognize.
	ProviderUnknown Provider = "unknown"
	// ProviderUndefined is the zero value: the Cluster is nil or has no provider label.
	ProviderUndefined Provider = ""
)
