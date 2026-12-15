// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package clusterconfig

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
)

func TestVariableValidation(t *testing.T) {
	valid := validClusterConfig()
	longDNS := strings.Repeat("a", 253)
	tooLongDNS := strings.Repeat("a", 254)

	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.ClusterConfigVariableName,
		new(v1alpha1.VSphereClusterConfig{}.VariableSchema()),
		true,
		NewVariable,
		capitest.VariableTestDef{Name: "valid", Vals: valid},
		capitest.VariableTestDef{Name: "server dns", Vals: withServer(valid, "vcenter.example.com")},
		capitest.VariableTestDef{Name: "server 253 character dns", Vals: withServer(valid, longDNS)},
		capitest.VariableTestDef{Name: "server single label", Vals: withServer(valid, "vcenter")},
		capitest.VariableTestDef{Name: "server ipv4", Vals: withServer(valid, "192.0.2.10")},
		capitest.VariableTestDef{Name: "server 254 characters", Vals: withServer(valid, tooLongDNS), ExpectError: true},
		capitest.VariableTestDef{
			Name:        "server invalid dotted quad",
			Vals:        withServer(valid, "256.1.1.1"),
			ExpectError: true,
		},
		capitest.VariableTestDef{Name: "server incomplete ipv4", Vals: withServer(valid, "192.0.2"), ExpectError: true},
		capitest.VariableTestDef{
			Name:        "server scheme",
			Vals:        withServer(valid, "https://vcenter.example.com"),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "server port",
			Vals:        withServer(valid, "vcenter.example.com:443"),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "server path",
			Vals:        withServer(valid, "vcenter.example.com/sdk"),
			ExpectError: true,
		},
		capitest.VariableTestDef{Name: "server ipv6", Vals: withServer(valid, "fd01::1"), ExpectError: true},
		capitest.VariableTestDef{Name: "missing vsphere", Vals: withoutVSphere(valid), ExpectError: true},
		capitest.VariableTestDef{Name: "missing controlPlaneEndpoint", Vals: withoutEndpoint(valid), ExpectError: true},
		capitest.VariableTestDef{Name: "missing credentials", Vals: withoutCredentials(valid), ExpectError: true},
		capitest.VariableTestDef{Name: "missing controlPlane", Vals: withoutControlPlane(valid), ExpectError: true},
		capitest.VariableTestDef{
			Name:        "missing controlPlane.vsphere",
			Vals:        withoutControlPlaneVSphere(valid),
			ExpectError: true,
		},
		capitest.VariableTestDef{Name: "malformed thumbprint", Vals: withThumbprint(valid, "zz"), ExpectError: true},
		capitest.VariableTestDef{Name: "valid thumbprint", Vals: withThumbprint(valid, "AA:BB:CC:DD")},
		capitest.VariableTestDef{Name: "ccm credentials rejected", Vals: withCCMCredentials(valid), ExpectError: true},
		capitest.VariableTestDef{Name: "cilium accepted", Vals: withCNI(valid, v1alpha1.CNIProviderCilium)},
		capitest.VariableTestDef{Name: "calico rejected", Vals: withCNI(valid, "Calico"), ExpectError: true},
		capitest.VariableTestDef{
			Name:        "credentials changed",
			Vals:        withCredentialName(valid, "other"),
			OldVals:     valid,
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:    "credentials unchanged",
			Vals:    valid,
			OldVals: valid,
		},
		capitest.VariableTestDef{Name: "datacenter with space", Vals: withDatacenter(valid, "my dc")},
		capitest.VariableTestDef{Name: "datacenter with colon", Vals: withDatacenter(valid, "dc: one #1")},
		capitest.VariableTestDef{Name: "datacenter digits", Vals: withDatacenter(valid, "0123")},
		capitest.VariableTestDef{Name: "datacenter comma", Vals: withDatacenter(valid, "a,b"), ExpectError: true},
		capitest.VariableTestDef{
			Name:        "datacenter leading space",
			Vals:        withDatacenter(valid, " dc"),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "datacenter trailing space",
			Vals:        withDatacenter(valid, "dc "),
			ExpectError: true,
		},
		capitest.VariableTestDef{
			Name:        "datacenter trailing nbsp",
			Vals:        withDatacenter(valid, "dc\u00a0"),
			ExpectError: true,
		},
		capitest.VariableTestDef{Name: "numCPUs below minimum", Vals: withNumCPUs(valid, 1), ExpectError: true},
		capitest.VariableTestDef{Name: "numCPUs minimum", Vals: withNumCPUs(valid, 2)},
	)
}

func validMachineDetails() v1alpha1.VSphereMachineDetails {
	return v1alpha1.VSphereMachineDetails{
		Template:   "tpl",
		Datacenter: "dc1",
		Networks:   []v1alpha1.VSphereNetwork{{Name: "net"}},
		NumCPUs:    2,
		MemoryMiB:  8192,
		DiskGiB:    80,
	}
}

func validClusterConfig() *v1alpha1.VSphereClusterConfigSpec {
	return &v1alpha1.VSphereClusterConfigSpec{
		VSphere: v1alpha1.VSphereSpec{
			Server: "vcenter.example.com",
			ControlPlaneEndpoint: v1alpha1.ControlPlaneEndpointSpec{
				Host: "192.0.2.10",
				Port: 6443,
			},
			Credentials: v1alpha1.VSphereCredentials{
				SecretRef: v1alpha1.LocalObjectReference{Name: "creds"},
			},
		},
		ControlPlane: v1alpha1.VSphereControlPlaneSpec{
			VSphere: v1alpha1.VSphereControlPlaneNodeSpec{
				MachineDetails: validMachineDetails(),
			},
		},
	}
}

func withServer(in *v1alpha1.VSphereClusterConfigSpec, server string) *v1alpha1.VSphereClusterConfigSpec {
	out := in.DeepCopy()
	out.VSphere.Server = server
	return out
}

func withThumbprint(in *v1alpha1.VSphereClusterConfigSpec, thumbprint string) *v1alpha1.VSphereClusterConfigSpec {
	out := in.DeepCopy()
	out.VSphere.Thumbprint = thumbprint
	return out
}

func withCredentialName(in *v1alpha1.VSphereClusterConfigSpec, name string) *v1alpha1.VSphereClusterConfigSpec {
	out := in.DeepCopy()
	out.VSphere.Credentials.SecretRef.Name = name
	return out
}

func withDatacenter(in *v1alpha1.VSphereClusterConfigSpec, datacenter string) *v1alpha1.VSphereClusterConfigSpec {
	out := in.DeepCopy()
	out.ControlPlane.VSphere.MachineDetails.Datacenter = datacenter
	return out
}

func withNumCPUs(in *v1alpha1.VSphereClusterConfigSpec, cpus int32) *v1alpha1.VSphereClusterConfigSpec {
	out := in.DeepCopy()
	out.ControlPlane.VSphere.MachineDetails.NumCPUs = cpus
	return out
}

func withoutVSphere(in *v1alpha1.VSphereClusterConfigSpec) map[string]any {
	return omit(in, "vsphere")
}

func withoutEndpoint(in *v1alpha1.VSphereClusterConfigSpec) map[string]any {
	return omit(in, "vsphere", "controlPlaneEndpoint")
}

func withoutCredentials(in *v1alpha1.VSphereClusterConfigSpec) map[string]any {
	return omit(in, "vsphere", "credentials")
}

func withoutControlPlane(in *v1alpha1.VSphereClusterConfigSpec) map[string]any {
	return omit(in, "controlPlane")
}

func withoutControlPlaneVSphere(in *v1alpha1.VSphereClusterConfigSpec) map[string]any {
	return omit(in, "controlPlane", "vsphere")
}

func omit(in any, keys ...string) map[string]any {
	raw, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		panic(err)
	}
	node := doc
	for _, key := range keys[:len(keys)-1] {
		next, ok := node[key].(map[string]any)
		if !ok {
			panic("missing " + key)
		}
		node = next
	}
	delete(node, keys[len(keys)-1])
	return doc
}

func withCNI(in *v1alpha1.VSphereClusterConfigSpec, provider string) *v1alpha1.VSphereClusterConfigSpec {
	out := in.DeepCopy()
	out.Addons = &v1alpha1.VSphereAddons{CNI: &v1alpha1.CNI{Provider: provider}}
	return out
}

func withCCMCredentials(in *v1alpha1.VSphereClusterConfigSpec) *v1alpha1.VSphereClusterConfigSpec {
	out := in.DeepCopy()
	out.Addons = &v1alpha1.VSphereAddons{
		GenericAddons: v1alpha1.GenericAddons{
			CCM: &v1alpha1.CCM{
				Credentials: &v1alpha1.CCMCredentials{
					SecretRef: v1alpha1.LocalObjectReference{Name: "ccm-creds"},
				},
			},
		},
	}
	return out
}
