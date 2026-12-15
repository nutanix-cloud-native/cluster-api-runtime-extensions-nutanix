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

var _ = Describe("Generate vSphere control-plane machine detail patches", func() {
	patchGenerator := func() mutation.GeneratePatches {
		return mutation.NewMetaGeneratePatchesHandler(
			"",
			helpers.TestEnv.Client,
			NewControlPlanePatch(),
		).(mutation.GeneratePatches)
	}

	details := v1alpha1.VSphereMachineDetails{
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
	}

	testDefs := []capitest.PatchTestDef{
		{
			Name: "unset variable",
		},
		{
			Name: "maps machine details and leaves server unset",
			Vars: []runtimehooksv1.Variable{
				capitest.VariableWithValue(
					v1alpha1.ClusterConfigVariableName,
					details,
					v1alpha1.ControlPlaneConfigVariableName,
					v1alpha1.VSphereVariableName,
					VariableName,
				),
			},
			RequestItem: request.NewCPVSphereMachineTemplateRequestItem(""),
			ExpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{Operation: "add", Path: "/spec/template/spec/template", ValueMatcher: gomega.Equal("tpl")},
				{Operation: "add", Path: "/spec/template/spec/datacenter", ValueMatcher: gomega.Equal("dc1")},
				{Operation: "add", Path: "/spec/template/spec/numCPUs", ValueMatcher: gomega.BeEquivalentTo(4)},
				{Operation: "add", Path: "/spec/template/spec/memoryMiB", ValueMatcher: gomega.BeEquivalentTo(8192)},
				{Operation: "add", Path: "/spec/template/spec/diskGiB", ValueMatcher: gomega.BeEquivalentTo(80)},
				{Operation: "add", Path: "/spec/template/spec/folder", ValueMatcher: gomega.Equal("folder-1")},
				{Operation: "add", Path: "/spec/template/spec/resourcePool", ValueMatcher: gomega.Equal("pool-1")},
				{Operation: "add", Path: "/spec/template/spec/datastore", ValueMatcher: gomega.Equal("ds-1")},
				{
					Operation:    "add",
					Path:         "/spec/template/spec/storagePolicyName",
					ValueMatcher: gomega.Equal("policy-1"),
				},
				{
					Operation: "add",
					Path:      "/spec/template/spec/network/devices",
					ValueMatcher: gomega.HaveExactElements(
						gomega.And(
							gomega.HaveKeyWithValue("networkName", "net-a"),
							gomega.HaveKeyWithValue("dhcp4", true),
						),
						gomega.And(
							gomega.HaveKeyWithValue("networkName", "net-b"),
							gomega.HaveKeyWithValue("dhcp4", true),
						),
					),
				},
			},
			UnexpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{Operation: "add", Path: "/spec/template/spec/server", ValueMatcher: gomega.Not(gomega.BeNil())},
				{Operation: "add", Path: "/spec/template/spec/thumbprint", ValueMatcher: gomega.Not(gomega.BeNil())},
			},
		},
	}

	for _, tt := range testDefs {
		It(tt.Name, func() {
			capitest.AssertGeneratePatches(GinkgoT(), patchGenerator, &tt)
		})
	}
})
