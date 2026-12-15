// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vspherecluster

import (
	"context"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	capvv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-provider-vsphere/api/govmomi/v1beta2"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/patches"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/patches/selectors"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/variables"
)

func NewPatch() *vsphereClusterPatchHandler {
	return &vsphereClusterPatchHandler{}
}

type vsphereClusterPatchHandler struct{}

func (h *vsphereClusterPatchHandler) Mutate(
	ctx context.Context,
	obj *unstructured.Unstructured,
	vars map[string]apiextensionsv1.JSON,
	holderRef runtimehooksv1.HolderReference,
	_ client.ObjectKey,
	_ mutation.ClusterGetter,
) error {
	log := ctrl.LoggerFrom(ctx).WithValues("holderRef", holderRef)

	vsphereVar, err := variables.Get[v1alpha1.VSphereSpec](
		vars,
		v1alpha1.ClusterConfigVariableName,
		v1alpha1.VSphereVariableName,
	)
	if err != nil {
		if variables.IsNotFoundError(err) {
			log.V(5).Info("vSphere cluster variable not defined, skipping patch")
			return nil
		}
		return err
	}

	return patches.MutateIfApplicable(
		obj,
		vars,
		&holderRef,
		selectors.InfrastructureCluster(capvv1.GroupVersion.Version, "VSphereClusterTemplate"),
		log,
		func(obj *capvv1.VSphereClusterTemplate) error {
			spec := &obj.Spec.Template.Spec
			spec.Server = vsphereVar.Server
			// An empty thumbprint is omitted, so CAPV falls back to its insecure default.
			spec.Thumbprint = vsphereVar.Thumbprint
			spec.IdentityRef = capvv1.VSphereIdentityReference{
				Kind: capvv1.SecretKind,
				Name: vsphereVar.Credentials.SecretRef.Name,
			}
			spec.ControlPlaneEndpoint = capvv1.APIEndpoint{
				Host: vsphereVar.ControlPlaneEndpoint.Host,
				Port: vsphereVar.ControlPlaneEndpoint.Port,
			}
			return nil
		},
	)
}
