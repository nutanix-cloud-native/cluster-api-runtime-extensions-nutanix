// Copyright 2023 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cni

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	capiutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/utils"
)

// DefaultMultusReleaseName is the Helm release name (and HelmChartProxy name prefix) for Multus.
const DefaultMultusReleaseName = "multus"

var ErrMultiplePodsCIDRBlocks = errors.New("cluster has more than 1 Pods network CIDR blocks")

// PodCIDR will return the Pods network CIDR.
// If not set returns an empty string.
// If more than 1 CIDRBlocks is defined will return an error.
func PodCIDR(cluster *clusterv1.Cluster) (string, error) {
	var subnets []string
	if len(cluster.Spec.ClusterNetwork.Pods.CIDRBlocks) > 0 {
		subnets = cluster.Spec.ClusterNetwork.Pods.CIDRBlocks
	}
	switch {
	case len(subnets) == 1:
		return cluster.Spec.ClusterNetwork.Pods.CIDRBlocks[0], nil
	case len(subnets) > 1:
		return "", ErrMultiplePodsCIDRBlocks
	default:
		return "", nil
	}
}

// SupportsBrownfieldImplicitMultus returns true if the cluster's infrastructure provider
// previously received automatic Multus deployments when addons.cni was configured.
func SupportsBrownfieldImplicitMultus(cluster *clusterv1.Cluster) bool {
	switch capiutils.GetProvider(cluster) {
	case "nutanix", "eks":
		return true
	default:
		return false
	}
}

// MultusHelmChartProxyKey returns the ObjectKey for a cluster's Multus HelmChartProxy
// when the cluster has a CAREN cluster-uuid annotation.
func MultusHelmChartProxyKey(cluster *clusterv1.Cluster) (ctrlclient.ObjectKey, bool) {
	if cluster == nil {
		return ctrlclient.ObjectKey{}, false
	}
	clusterUUID := cluster.GetAnnotations()[v1alpha1.ClusterUUIDAnnotationKey]
	if clusterUUID == "" {
		return ctrlclient.ObjectKey{}, false
	}
	return ctrlclient.ObjectKey{
		Namespace: cluster.Namespace,
		Name:      fmt.Sprintf("%s-%s", DefaultMultusReleaseName, clusterUUID),
	}, true
}

// HasActiveMultusHelmChartProxy checks whether a non-deleting Multus HelmChartProxy exists for the cluster.
func HasActiveMultusHelmChartProxy(
	ctx context.Context,
	reader ctrlclient.Reader,
	cluster *clusterv1.Cluster,
) (key ctrlclient.ObjectKey, active bool, err error) {
	key, ok := MultusHelmChartProxyKey(cluster)
	if !ok {
		return ctrlclient.ObjectKey{}, false, nil
	}
	hcp := &caaphv1.HelmChartProxy{}
	if err := reader.Get(ctx, key, hcp); err != nil {
		if apierrors.IsNotFound(err) {
			return key, false, nil
		}
		return key, false, fmt.Errorf("failed to get Multus HelmChartProxy %s: %w", key, err)
	}
	return key, hcp.DeletionTimestamp.IsZero(), nil
}

// IsMultusActive returns true when Multus is explicitly enabled in cniCfg or when the cluster
// is a brownfield Nutanix/EKS cluster with an active Multus HelmChartProxy.
func IsMultusActive(
	ctx context.Context,
	reader ctrlclient.Reader,
	cluster *clusterv1.Cluster,
	cniCfg *v1alpha1.CNI,
) (bool, error) {
	if cniCfg == nil {
		return false, nil
	}
	if cniCfg.Multus != nil {
		return true, nil
	}
	if !SupportsBrownfieldImplicitMultus(cluster) {
		return false, nil
	}
	_, active, err := HasActiveMultusHelmChartProxy(ctx, reader, cluster)
	return active, err
}
