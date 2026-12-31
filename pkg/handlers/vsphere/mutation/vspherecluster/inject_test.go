// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vspherecluster

import (
	"encoding/json"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	capvv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-provider-vsphere/api/govmomi/v1beta2"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/internal/test/request"
)

func TestVSphereClusterPatch(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "vSphere cluster suite")
}

var _ = Describe("Generate vSphere cluster patches", func() {
	patchGenerator := func() mutation.GeneratePatches {
		return mutation.NewMetaGeneratePatchesHandler("", fake.NewClientBuilder().Build(), NewPatch()).(mutation.GeneratePatches)
	}

	It("leaves the fixture unchanged when the variable is unset", func() {
		item := request.NewVSphereClusterTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), nil, item)
		Expect(err).NotTo(HaveOccurred())
		Expect(patched).To(MatchJSON(item.Object.Raw))
	})

	It("sets server, identity, and endpoint", func() {
		item := request.NewVSphereClusterTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), []runtimehooksv1.Variable{
			capitest.VariableWithValue(
				v1alpha1.ClusterConfigVariableName,
				v1alpha1.VSphereSpec{
					Server:     "vcenter.example.com",
					Thumbprint: "AA:BB:CC:DD",
					ControlPlaneEndpoint: v1alpha1.ControlPlaneEndpointSpec{
						Host: "192.0.2.10",
						Port: 6443,
					},
					Credentials: v1alpha1.VSphereCredentials{
						SecretRef: v1alpha1.LocalObjectReference{Name: "vsphere-creds"},
					},
				},
				v1alpha1.VSphereVariableName,
			),
		}, item)
		Expect(err).NotTo(HaveOccurred())

		got := &capvv1.VSphereClusterTemplate{}
		Expect(json.Unmarshal(patched, got)).To(Succeed())
		spec := got.Spec.Template.Spec
		Expect(spec.Server).To(Equal("vcenter.example.com"))
		Expect(spec.Thumbprint).To(Equal("AA:BB:CC:DD"))
		Expect(spec.IdentityRef.Kind).To(Equal(capvv1.SecretKind))
		Expect(spec.IdentityRef.Name).To(Equal("vsphere-creds"))
		Expect(spec.ControlPlaneEndpoint.Host).To(Equal("192.0.2.10"))
		Expect(spec.ControlPlaneEndpoint.Port).To(Equal(int32(6443)))
	})

	It("omits an empty thumbprint", func() {
		item := request.NewVSphereClusterTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), []runtimehooksv1.Variable{
			capitest.VariableWithValue(
				v1alpha1.ClusterConfigVariableName,
				v1alpha1.VSphereSpec{
					Server: "vcenter.example.com",
					ControlPlaneEndpoint: v1alpha1.ControlPlaneEndpointSpec{
						Host: "192.0.2.10",
						Port: 6443,
					},
					Credentials: v1alpha1.VSphereCredentials{
						SecretRef: v1alpha1.LocalObjectReference{Name: "vsphere-creds"},
					},
				},
				v1alpha1.VSphereVariableName,
			),
		}, item)
		Expect(err).NotTo(HaveOccurred())

		got := &capvv1.VSphereClusterTemplate{}
		Expect(json.Unmarshal(patched, got)).To(Succeed())
		Expect(got.Spec.Template.Spec.Server).To(Equal("vcenter.example.com"))
		Expect(got.Spec.Template.Spec.Thumbprint).To(BeEmpty())
	})
})
