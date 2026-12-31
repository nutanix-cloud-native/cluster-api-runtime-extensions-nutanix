// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package machinedetails

import (
	"context"
	"fmt"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	capvv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-provider-vsphere/api/govmomi/v1beta2"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/patches"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/variables"
)

const (
	// VariableName is the external patch variable name.
	VariableName = "machineDetails"
)

type vsphereMachineDetailsPatchHandler struct {
	metaVariableName  string
	variableFieldPath []string
	patchSelector     clusterv1.PatchSelector
}

func newVSphereMachineDetailsPatchHandler(
	metaVariableName string,
	variableFieldPath []string,
	patchSelector clusterv1.PatchSelector,
) *vsphereMachineDetailsPatchHandler {
	return &vsphereMachineDetailsPatchHandler{
		metaVariableName:  metaVariableName,
		variableFieldPath: variableFieldPath,
		patchSelector:     patchSelector,
	}
}

func (h *vsphereMachineDetailsPatchHandler) Mutate(
	ctx context.Context,
	obj *unstructured.Unstructured,
	vars map[string]apiextensionsv1.JSON,
	holderRef runtimehooksv1.HolderReference,
	_ client.ObjectKey,
	_ mutation.ClusterGetter,
) error {
	log := ctrl.LoggerFrom(ctx).WithValues("holderRef", holderRef)

	details, err := variables.Get[v1alpha1.VSphereMachineDetails](
		vars,
		h.metaVariableName,
		h.variableFieldPath...,
	)
	if err != nil {
		if variables.IsNotFoundError(err) {
			log.V(5).Info("vSphere machine details variable not defined, skipping patch")
			return nil
		}
		return err
	}

	return patches.MutateIfApplicable(
		obj,
		vars,
		&holderRef,
		h.patchSelector,
		log,
		func(obj *capvv1.VSphereMachineTemplate) error {
			if h.metaVariableName == v1alpha1.WorkerConfigVariableName {
				if err := rejectOtherDatacenter(vars, details.Datacenter); err != nil {
					return err
				}
			}
			applyMachineDetails(&obj.Spec.Template.Spec, details)
			return nil
		},
	)
}

// rejectOtherDatacenter fails a worker patch whose datacenter is not the control-plane
// datacenter. The CPI config lists only that datacenter, so a MachineDeployment override
// in another datacenter would boot without a providerID.
func rejectOtherDatacenter(vars map[string]apiextensionsv1.JSON, workerDatacenter string) error {
	controlPlane, err := variables.Get[v1alpha1.VSphereMachineDetails](
		vars,
		v1alpha1.ClusterConfigVariableName,
		v1alpha1.ControlPlaneConfigVariableName,
		v1alpha1.VSphereVariableName,
		VariableName,
	)
	if err != nil {
		return fmt.Errorf(
			"worker datacenter %q requires clusterConfig.controlPlane.vsphere.machineDetails.datacenter: %w",
			workerDatacenter,
			err,
		)
	}
	if controlPlane.Datacenter != workerDatacenter {
		return fmt.Errorf(
			"worker datacenter %q must match the control-plane datacenter %q; the vSphere CPI searches only that datacenter",
			workerDatacenter,
			controlPlane.Datacenter,
		)
	}
	return nil
}

func applyMachineDetails(spec *capvv1.VSphereMachineSpec, details v1alpha1.VSphereMachineDetails) {
	spec.Template = details.Template
	spec.Datacenter = details.Datacenter
	spec.NumCPUs = details.NumCPUs
	spec.MemoryMiB = details.MemoryMiB
	spec.DiskGiB = details.DiskGiB

	devices := make([]capvv1.NetworkDeviceSpec, len(details.Networks))
	for i, network := range details.Networks {
		devices[i] = capvv1.NetworkDeviceSpec{
			NetworkName: network.Name,
			DHCP4:       new(true),
		}
	}
	spec.Network.Devices = devices

	// Optional placement fields are copied only when set. server and thumbprint stay unset so CAPV
	// uses the VSphereCluster values.
	if details.Folder != "" {
		spec.Folder = details.Folder
	}
	if details.ResourcePool != "" {
		spec.ResourcePool = details.ResourcePool
	}
	if details.Datastore != "" {
		spec.Datastore = details.Datastore
	}
	if details.StoragePolicyName != "" {
		spec.StoragePolicyName = details.StoragePolicyName
	}
}
