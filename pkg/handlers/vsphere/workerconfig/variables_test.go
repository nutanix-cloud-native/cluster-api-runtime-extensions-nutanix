// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package workerconfig

import (
	"encoding/json"
	"testing"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
)

func TestVariableValidation(t *testing.T) {
	valid := validWorkerConfig()

	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.WorkerConfigVariableName,
		new(v1alpha1.VSphereWorkerNodeConfig{}.VariableSchema()),
		true,
		NewVariable,
		capitest.VariableTestDef{Name: "valid", Vals: valid},
		capitest.VariableTestDef{Name: "missing vsphere", Vals: withoutVSphere(valid), ExpectError: true},
		capitest.VariableTestDef{
			Name:        "missing template",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Template = "" }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "missing datacenter",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = "" }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "missing networks",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Networks = nil }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name: "empty networks",
			Vals: withDetails(
				valid,
				func(d *v1alpha1.VSphereMachineDetails) { d.Networks = []v1alpha1.VSphereNetwork{} },
			),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "numCPUs 1",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.NumCPUs = 1 }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name: "numCPUs 2",
			Vals: withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.NumCPUs = 2 }),
		},
		capitest.VariableTestDef{
			Name:        "memoryMiB 512",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.MemoryMiB = 512 }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "datacenter comma",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = "a,b" }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "datacenter leading space",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = " dc" }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "datacenter trailing space",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = "dc " }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "datacenter trailing nbsp",
			Vals:        withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = "dc\u00a0" }),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name: "datacenter with space",
			Vals: withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = "my dc" }),
		},
		capitest.VariableTestDef{
			Name: "datacenter with colon",
			Vals: withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = "dc: one #1" }),
		},
		capitest.VariableTestDef{
			Name: "datacenter digits",
			Vals: withDetails(valid, func(d *v1alpha1.VSphereMachineDetails) { d.Datacenter = "0123" }),
		},
	)
}

func validWorkerConfig() *v1alpha1.VSphereWorkerNodeConfigSpec {
	return &v1alpha1.VSphereWorkerNodeConfigSpec{
		VSphere: v1alpha1.VSphereWorkerNodeSpec{
			MachineDetails: v1alpha1.VSphereMachineDetails{
				Template:   "tpl",
				Datacenter: "dc1",
				Networks:   []v1alpha1.VSphereNetwork{{Name: "net"}},
				NumCPUs:    2,
				MemoryMiB:  8192,
				DiskGiB:    80,
			},
		},
	}
}

func withoutVSphere(in *v1alpha1.VSphereWorkerNodeConfigSpec) map[string]any {
	raw, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		panic(err)
	}
	delete(doc, "vsphere")
	return doc
}

func withDetails(
	in *v1alpha1.VSphereWorkerNodeConfigSpec,
	mutate func(*v1alpha1.VSphereMachineDetails),
) *v1alpha1.VSphereWorkerNodeConfigSpec {
	out := in.DeepCopy()
	mutate(&out.VSphere.MachineDetails)
	return out
}
