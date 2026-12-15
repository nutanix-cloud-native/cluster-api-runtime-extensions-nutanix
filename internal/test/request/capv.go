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
		&capvv1.VSphereMachineTemplate{
			TypeMeta: metav1.TypeMeta{
				APIVersion: capvv1.GroupVersion.String(),
				Kind:       "VSphereMachineTemplate",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "vsphere-machine-template",
				Namespace: "vsphere-cluster",
			},
		},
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
		&capvv1.VSphereMachineTemplate{
			TypeMeta: metav1.TypeMeta{
				APIVersion: capvv1.GroupVersion.String(),
				Kind:       "VSphereMachineTemplate",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "vsphere-machine-template",
				Namespace: "vsphere-cluster",
			},
		},
		&runtimehooksv1.HolderReference{
			APIVersion: clusterv1.GroupVersion.String(),
			Kind:       "MachineDeployment",
			FieldPath:  "spec.template.spec.infrastructureRef",
		},
		uid,
	)
}
