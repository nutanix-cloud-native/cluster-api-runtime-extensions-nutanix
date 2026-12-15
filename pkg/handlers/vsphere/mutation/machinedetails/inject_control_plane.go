// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package machinedetails

import (
	capvv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-provider-vsphere/api/govmomi/v1beta2"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/patches/selectors"
)

func NewControlPlanePatch() *vsphereMachineDetailsPatchHandler {
	return newVSphereMachineDetailsPatchHandler(
		v1alpha1.ClusterConfigVariableName,
		[]string{
			v1alpha1.ControlPlaneConfigVariableName,
			v1alpha1.VSphereVariableName,
			VariableName,
		},
		selectors.InfrastructureControlPlaneMachines(
			capvv1.GroupVersion.Version,
			"VSphereMachineTemplate",
		),
	)
}
