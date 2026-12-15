// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package machinedetails

import (
	"encoding/json"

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

var _ = Describe("Generate vSphere control-plane machine detail patches", func() {
	patchGenerator := func() mutation.GeneratePatches {
		return mutation.NewMetaGeneratePatchesHandler(
			"",
			fake.NewClientBuilder().Build(),
			NewControlPlanePatch(),
		).(mutation.GeneratePatches)
	}

	It("leaves the fixture unchanged when the variable is unset", func() {
		item := request.NewCPVSphereMachineTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), nil, item)
		Expect(err).NotTo(HaveOccurred())
		Expect(patched).To(MatchJSON(item.Object.Raw))
	})

	It("maps machine details and leaves server unset", func() {
		item := request.NewCPVSphereMachineTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), []runtimehooksv1.Variable{
			capitest.VariableWithValue(
				v1alpha1.ClusterConfigVariableName,
				v1alpha1.VSphereMachineDetails{
					Template:          "tpl",
					Datacenter:        "dc1",
					Networks:          []v1alpha1.VSphereNetwork{{Name: "net-a"}, {Name: "net-b"}},
					NumCPUs:           4,
					MemoryMiB:         8192,
					DiskGiB:           80,
					Folder:            "folder-1",
					ResourcePool:      "pool-1",
					Datastore:         "ds-1",
					StoragePolicyName: "policy-1",
				},
				v1alpha1.ControlPlaneConfigVariableName,
				v1alpha1.VSphereVariableName,
				VariableName,
			),
		}, item)
		Expect(err).NotTo(HaveOccurred())

		spec := machineSpec(patched)
		Expect(spec.Template).To(Equal("tpl"))
		Expect(spec.Datacenter).To(Equal("dc1"))
		Expect(spec.NumCPUs).To(Equal(int32(4)))
		Expect(spec.MemoryMiB).To(Equal(int64(8192)))
		Expect(spec.DiskGiB).To(Equal(int32(80)))
		Expect(spec.Folder).To(Equal("folder-1"))
		Expect(spec.ResourcePool).To(Equal("pool-1"))
		Expect(spec.Datastore).To(Equal("ds-1"))
		Expect(spec.StoragePolicyName).To(Equal("policy-1"))
		Expect(spec.Server).To(BeEmpty())
		Expect(spec.Thumbprint).To(BeEmpty())
		Expect(spec.Network.Devices).To(HaveLen(2))
		Expect(spec.Network.Devices[0].NetworkName).To(Equal("net-a"))
		Expect(spec.Network.Devices[1].NetworkName).To(Equal("net-b"))
		Expect(spec.Network.Devices[0].DHCP4).NotTo(BeNil())
		Expect(*spec.Network.Devices[0].DHCP4).To(BeTrue())
		Expect(*spec.Network.Devices[1].DHCP4).To(BeTrue())
	})

	It("leaves unset placement fields absent", func() {
		item := request.NewCPVSphereMachineTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), []runtimehooksv1.Variable{
			capitest.VariableWithValue(
				v1alpha1.ClusterConfigVariableName,
				v1alpha1.VSphereMachineDetails{
					Template:   "tpl",
					Datacenter: "dc1",
					Networks:   []v1alpha1.VSphereNetwork{{Name: "net"}},
					NumCPUs:    2,
					MemoryMiB:  4096,
					DiskGiB:    40,
				},
				v1alpha1.ControlPlaneConfigVariableName,
				v1alpha1.VSphereVariableName,
				VariableName,
			),
		}, item)
		Expect(err).NotTo(HaveOccurred())

		spec := machineSpec(patched)
		Expect(spec.MemoryMiB).To(Equal(int64(4096)))
		Expect(spec.DiskGiB).To(Equal(int32(40)))
		Expect(spec.Folder).To(BeEmpty())
		Expect(spec.ResourcePool).To(BeEmpty())
		Expect(spec.Datastore).To(BeEmpty())
		Expect(spec.StoragePolicyName).To(BeEmpty())
		Expect(spec.Server).To(BeEmpty())
		Expect(spec.Thumbprint).To(BeEmpty())
	})
})

func machineSpec(raw []byte) capvv1.VSphereMachineSpec {
	got := &capvv1.VSphereMachineTemplate{}
	Expect(json.Unmarshal(raw, got)).To(Succeed())
	return got.Spec.Template.Spec
}
