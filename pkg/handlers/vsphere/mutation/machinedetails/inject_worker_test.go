// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package machinedetails

import (
	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/internal/test/request"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/test/helpers"
)

var _ = Describe("Generate vSphere worker machine detail patches", func() {
	patchGenerator := func() mutation.GeneratePatches {
		return mutation.NewMetaGeneratePatchesHandler(
			"",
			helpers.TestEnv.Client,
			NewWorkerPatch(),
		).(mutation.GeneratePatches)
	}

	testDefs := []capitest.PatchTestDef{
		{
			Name: "unset workerConfig",
		},
		{
			Name: "maps worker machine details",
			Vars: []runtimehooksv1.Variable{
				capitest.VariableWithValue(
					v1alpha1.WorkerConfigVariableName,
					v1alpha1.VSphereMachineDetails{
						Template:   "worker-tpl",
						Datacenter: "dc1",
						Networks:   []v1alpha1.VSphereNetwork{{Name: "net"}},
						NumCPUs:    2,
						MemoryMiB:  4096,
						DiskGiB:    40,
					},
					v1alpha1.VSphereVariableName,
					VariableName,
				),
			},
			RequestItem: request.NewWorkerVSphereMachineTemplateRequestItem(""),
			ExpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{Operation: "add", Path: "/spec/template/spec/template", ValueMatcher: gomega.Equal("worker-tpl")},
				{Operation: "add", Path: "/spec/template/spec/datacenter", ValueMatcher: gomega.Equal("dc1")},
				{Operation: "add", Path: "/spec/template/spec/numCPUs", ValueMatcher: gomega.BeEquivalentTo(2)},
				{
					Operation: "add",
					Path:      "/spec/template/spec/network/devices",
					ValueMatcher: gomega.ConsistOf(
						gomega.And(
							gomega.HaveKeyWithValue("networkName", "net"),
							gomega.HaveKeyWithValue("dhcp4", true),
						),
					),
				},
			},
		},
	}

	for _, tt := range testDefs {
		It(tt.Name, func() {
			capitest.AssertGeneratePatches(GinkgoT(), patchGenerator, &tt)
		})
	}
})
