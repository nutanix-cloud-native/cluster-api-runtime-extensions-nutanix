// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vsphere

import (
	"context"
	"strings"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ClusterConfigVarsExtensionPrefix is the discover-variables extension a ClusterClass must
// reference before CAREN applies vSphere lifecycle behaviour.
const ClusterConfigVarsExtensionPrefix = "vsphereclusterconfigvars-dv."

// UsesCARENVSphereVariables reports whether the Cluster's ClusterClass discovers variables
// through CAREN's vSphere cluster-config handler. The class namespace defaults to the Cluster's.
func UsesCARENVSphereVariables(
	ctx context.Context,
	c client.Reader,
	cluster *clusterv1.Cluster,
) (bool, error) {
	className := cluster.Spec.Topology.ClassRef.Name
	if className == "" {
		return false, nil
	}
	classNamespace := cluster.Spec.Topology.ClassRef.Namespace
	if classNamespace == "" {
		classNamespace = cluster.Namespace
	}

	class := &clusterv1.ClusterClass{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: classNamespace, Name: className}, class); err != nil {
		return false, err
	}

	for _, patch := range class.Spec.Patches {
		if patch.External == nil {
			continue
		}
		if strings.HasPrefix(patch.External.DiscoverVariablesExtension, ClusterConfigVarsExtensionPrefix) {
			return true, nil
		}
	}
	return false, nil
}
