// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vspherecluster

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/internal/test/request"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/test/helpers"
)

func TestVSphereClusterPatch(t *testing.T) {
	gomega.RegisterFailHandler(Fail)
	RunSpecs(t, "vSphere cluster suite")
}

var _ = Describe("Generate vSphere cluster patches", func() {
	patchGenerator := func() mutation.GeneratePatches {
		return mutation.NewMetaGeneratePatchesHandler("", helpers.TestEnv.Client, NewPatch()).(mutation.GeneratePatches)
	}

	testDefs := []capitest.PatchTestDef{
		{
			Name: "unset variable",
		},
		{
			Name: "sets server, identity, endpoint and thumbprint",
			Vars: []runtimehooksv1.Variable{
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
			},
			RequestItem: request.NewVSphereClusterTemplateRequestItem(""),
			ExpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{
					Operation:    "add",
					Path:         "/spec/template/spec/server",
					ValueMatcher: gomega.Equal("vcenter.example.com"),
				},
				{
					Operation:    "add",
					Path:         "/spec/template/spec/thumbprint",
					ValueMatcher: gomega.Equal("AA:BB:CC:DD"),
				},
				{
					Operation:    "add",
					Path:         "/spec/template/spec/identityRef/kind",
					ValueMatcher: gomega.Equal("Secret"),
				},
				{
					Operation:    "add",
					Path:         "/spec/template/spec/identityRef/name",
					ValueMatcher: gomega.Equal("vsphere-creds"),
				},
				{
					Operation:    "add",
					Path:         "/spec/template/spec/controlPlaneEndpoint/host",
					ValueMatcher: gomega.Equal("192.0.2.10"),
				},
				{
					Operation:    "add",
					Path:         "/spec/template/spec/controlPlaneEndpoint/port",
					ValueMatcher: gomega.BeEquivalentTo(6443),
				},
			},
		},
		{
			Name: "omits an empty thumbprint",
			Vars: []runtimehooksv1.Variable{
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
			},
			RequestItem: request.NewVSphereClusterTemplateRequestItem(""),
			ExpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{
					Operation:    "add",
					Path:         "/spec/template/spec/server",
					ValueMatcher: gomega.Equal("vcenter.example.com"),
				},
			},
			UnexpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{
					Operation:    "add",
					Path:         "/spec/template/spec/thumbprint",
					ValueMatcher: gomega.Not(gomega.BeNil()),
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
