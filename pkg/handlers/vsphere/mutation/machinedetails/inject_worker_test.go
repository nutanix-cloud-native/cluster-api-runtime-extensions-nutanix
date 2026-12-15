// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package machinedetails

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/internal/test/request"
)

var _ = Describe("Generate vSphere worker machine detail patches", func() {
	patchGenerator := func() mutation.GeneratePatches {
		return mutation.NewMetaGeneratePatchesHandler(
			"",
			fake.NewClientBuilder().Build(),
			NewWorkerPatch(),
		).(mutation.GeneratePatches)
	}

	workerBuiltin := capitest.VariableWithValue(
		runtimehooksv1.BuiltinsName,
		apiextensionsv1.JSON{Raw: []byte(`{"machineDeployment":{"class":"default-worker"}}`)},
	)

	It("leaves the fixture unchanged when workerConfig is unset", func() {
		item := request.NewWorkerVSphereMachineTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), []runtimehooksv1.Variable{workerBuiltin}, item)
		Expect(err).NotTo(HaveOccurred())
		Expect(patched).To(MatchJSON(item.Object.Raw))
	})

	It("maps worker machine details", func() {
		item := request.NewWorkerVSphereMachineTemplateRequestItem("")
		patched, err := request.ApplyGeneratePatches(patchGenerator(), []runtimehooksv1.Variable{
			workerDetails("dc1"),
			controlPlaneDatacenter("dc1"),
			workerBuiltin,
		}, item)
		Expect(err).NotTo(HaveOccurred())

		spec := machineSpec(patched)
		Expect(spec.Template).To(Equal("worker-tpl"))
		Expect(spec.Datacenter).To(Equal("dc1"))
		Expect(spec.NumCPUs).To(Equal(int32(2)))
		Expect(spec.MemoryMiB).To(Equal(int64(4096)))
		Expect(spec.DiskGiB).To(Equal(int32(40)))
		Expect(spec.Network.Devices).To(HaveLen(1))
		Expect(spec.Network.Devices[0].NetworkName).To(Equal("net"))
		Expect(spec.Network.Devices[0].DHCP4).NotTo(BeNil())
		Expect(*spec.Network.Devices[0].DHCP4).To(BeTrue())
		Expect(spec.Server).To(BeEmpty())
		Expect(spec.Thumbprint).To(BeEmpty())
	})

	It("rejects a MachineDeployment datacenter override that differs from the control plane", func() {
		item := request.NewWorkerVSphereMachineTemplateRequestItem("")
		_, err := request.ApplyGeneratePatches(patchGenerator(), []runtimehooksv1.Variable{
			workerDetails("worker-dc"),
			controlPlaneDatacenter("cp-dc"),
			workerBuiltin,
		}, item)
		Expect(err).To(MatchError(ContainSubstring(`worker datacenter "worker-dc"`)))
		Expect(err).To(MatchError(ContainSubstring(`control-plane datacenter "cp-dc"`)))
	})
})

func workerDetails(datacenter string) runtimehooksv1.Variable {
	return capitest.VariableWithValue(
		v1alpha1.WorkerConfigVariableName,
		v1alpha1.VSphereMachineDetails{
			Template:   "worker-tpl",
			Datacenter: datacenter,
			Networks:   []v1alpha1.VSphereNetwork{{Name: "net"}},
			NumCPUs:    2,
			MemoryMiB:  4096,
			DiskGiB:    40,
		},
		v1alpha1.VSphereVariableName,
		VariableName,
	)
}

func controlPlaneDatacenter(datacenter string) runtimehooksv1.Variable {
	return capitest.VariableWithValue(
		v1alpha1.ClusterConfigVariableName,
		v1alpha1.VSphereMachineDetails{Datacenter: datacenter},
		v1alpha1.ControlPlaneConfigVariableName,
		v1alpha1.VSphereVariableName,
		VariableName,
	)
}
