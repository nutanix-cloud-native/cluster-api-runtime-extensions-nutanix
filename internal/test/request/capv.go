// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package request

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	controlplanev1 "sigs.k8s.io/cluster-api/api/controlplane/kubeadm/v1beta2"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"

	capvv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-provider-vsphere/api/govmomi/v1beta2"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest/request"
)

func NewVSphereClusterTemplateRequestItem(
	uid types.UID,
) runtimehooksv1.GeneratePatchesRequestItem {
	return request.NewRequestItem(
		&capvv1.VSphereClusterTemplate{
			TypeMeta: metav1.TypeMeta{
				APIVersion: capvv1.GroupVersion.String(),
				Kind:       "VSphereClusterTemplate",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "vsphere-cluster-template",
				Namespace: "vsphere-cluster",
			},
			Spec: capvv1.VSphereClusterTemplateSpec{
				Template: capvv1.VSphereClusterTemplateResource{
					Spec: capvv1.VSphereClusterSpec{
						Server:     "PLACEHOLDER",
						Thumbprint: "AA:BB:CC:DD",
						IdentityRef: capvv1.VSphereIdentityReference{
							Kind: capvv1.SecretKind,
							Name: "PLACEHOLDER",
						},
						ControlPlaneEndpoint: capvv1.APIEndpoint{
							Host: "PLACEHOLDER",
							Port: 1,
						},
					},
				},
			},
		},
		&runtimehooksv1.HolderReference{
			APIVersion: clusterv1.GroupVersion.String(),
			Kind:       "Cluster",
			FieldPath:  "spec.infrastructureRef",
			Name:       request.ClusterName,
			Namespace:  request.Namespace,
		},
		uid,
	)
}

func NewCPVSphereMachineTemplateRequestItem(
	uid types.UID,
) runtimehooksv1.GeneratePatchesRequestItem {
	return request.NewRequestItem(
		vsphereMachineTemplate("vsphere-control-plane-template"),
		&runtimehooksv1.HolderReference{
			APIVersion: controlplanev1.GroupVersion.String(),
			Kind:       "KubeadmControlPlane",
			FieldPath:  "spec.machineTemplate.infrastructureRef",
		},
		uid,
	)
}

func NewWorkerVSphereMachineTemplateRequestItem(
	uid types.UID,
) runtimehooksv1.GeneratePatchesRequestItem {
	return request.NewRequestItem(
		vsphereMachineTemplate("vsphere-worker-template"),
		&runtimehooksv1.HolderReference{
			APIVersion: clusterv1.GroupVersion.String(),
			Kind:       "MachineDeployment",
			FieldPath:  "spec.template.spec.infrastructureRef",
		},
		uid,
	)
}

func vsphereMachineTemplate(name string) *capvv1.VSphereMachineTemplate {
	machine := &capvv1.VSphereMachineTemplate{
		TypeMeta: metav1.TypeMeta{
			APIVersion: capvv1.GroupVersion.String(),
			Kind:       "VSphereMachineTemplate",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "vsphere-cluster",
		},
	}
	// Fields live on the embedded clone spec. A composite literal of those promoted
	// fields is rejected by the module's Go language version.
	spec := &machine.Spec.Template.Spec
	spec.Template = "PLACEHOLDER"
	spec.Datacenter = "PLACEHOLDER"
	spec.NumCPUs = 2
	spec.MemoryMiB = 2048
	spec.DiskGiB = 20
	spec.Network.Devices = []capvv1.NetworkDeviceSpec{{
		NetworkName: "PLACEHOLDER",
		DHCP4:       new(true),
	}}
	return machine
}
