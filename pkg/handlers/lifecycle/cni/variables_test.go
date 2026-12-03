// Copyright 2023 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cni

import (
	"testing"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
	awsclusterconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/aws/clusterconfig"
	dockerclusterconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/docker/clusterconfig"
	eksclusterconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/eks/clusterconfig"
	nutanixclusterconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/nutanix/clusterconfig"
)

var testDefs = []capitest.VariableTestDef{{
	Name: "set with valid provider using ClusterResourceSet strategy",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCalico,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyClusterResourceSet,
				},
			},
		},
	},
}, {
	Name: "set with valid provider using HelmAddon strategy",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCalico,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
				},
			},
		},
	},
}, {
	Name: "set with valid provider using HelmAddon strategy and custom helm values",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					AddonConfig: v1alpha1.AddonConfig{
						Values: &v1alpha1.AddonValues{
							SourceRef: &v1alpha1.ValuesReference{
								Name: "custom-cilium-cni-helm-values",
								Kind: "ConfigMap",
							},
						},
					},
				},
			},
		},
	},
}, {
	Name: "set with valid provider using HelmAddon strategy and image pull credentials",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					ImagePullCredentials: &v1alpha1.ImagePullCredentials{
						SecretRef: v1alpha1.LocalObjectReference{
							Name: "my-image-pull-secret",
						},
					},
				},
			},
		},
	},
}, {
	Name: "set with Multus enabled using default configuration",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					Multus:   &v1alpha1.Multus{},
				},
			},
		},
	},
}, {
	Name: "set with Multus enabled and custom values ConfigMap",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					Multus: &v1alpha1.Multus{
						AddonConfig: v1alpha1.AddonConfig{
							Values: &v1alpha1.AddonValues{
								SourceRef: &v1alpha1.ValuesReference{
									Name: "custom-multus-helm-values",
									Kind: "ConfigMap",
								},
							},
						},
					},
				},
			},
		},
	},
}, {
	Name: "set with Multus invalid values sourceRef kind",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					Multus: &v1alpha1.Multus{
						AddonConfig: v1alpha1.AddonConfig{
							Values: &v1alpha1.AddonValues{
								SourceRef: &v1alpha1.ValuesReference{
									Name: "custom-multus-helm-values",
									Kind: "Secret",
								},
							},
						},
					},
				},
			},
		},
	},
	ExpectError: true,
}, {
	Name: "set with Multus empty values sourceRef name",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					Multus: &v1alpha1.Multus{
						AddonConfig: v1alpha1.AddonConfig{
							Values: &v1alpha1.AddonValues{
								SourceRef: &v1alpha1.ValuesReference{
									Name: "",
									Kind: "ConfigMap",
								},
							},
						},
					},
				},
			},
		},
	},
	ExpectError: true,
}, {
	Name: "set with invalid provider",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: "invalid-provider",
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyClusterResourceSet,
				},
			},
		},
	},
	ExpectError: true,
}, {
	Name: "set with invalid strategy",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCalico,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategy("invalid-strategy"),
				},
			},
		},
	},
	ExpectError: true,
}}

var nutanixFlowTestDefs = []capitest.VariableTestDef{{
	Name: "set with Flow provider using HelmAddon strategy",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderFlow,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
				},
			},
		},
	},
}, {
	Name: "set with Flow provider using HelmAddon strategy and custom helm values",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderFlow,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					AddonConfig: v1alpha1.AddonConfig{
						Values: &v1alpha1.AddonValues{
							SourceRef: &v1alpha1.ValuesReference{
								Name: "custom-flow-cni-helm-values",
								Kind: "ConfigMap",
							},
						},
					},
				},
			},
		},
	},
}, {
	Name: "set with Flow provider using HelmAddon strategy and image pull credentials",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderFlow,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					ImagePullCredentials: &v1alpha1.ImagePullCredentials{
						SecretRef: v1alpha1.LocalObjectReference{
							Name: "flow-docker-hub-secret",
						},
					},
				},
			},
		},
	},
}, {
	Name: "set with Flow provider and Multus enabled",
	Vals: apivariables.ClusterConfigSpec{
		Addons: &apivariables.Addons{
			CNI: &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderFlow,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					Multus:   &v1alpha1.Multus{},
				},
			},
		},
	},
}}

func TestVariableValidation_AWS(t *testing.T) {
	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.ClusterConfigVariableName,
		new(v1alpha1.AWSClusterConfig{}.VariableSchema()),
		true,
		awsclusterconfig.NewVariable,
		testDefs...,
	)
}

func TestVariableValidation_Docker(t *testing.T) {
	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.ClusterConfigVariableName,
		new(v1alpha1.DockerClusterConfig{}.VariableSchema()),
		true,
		dockerclusterconfig.NewVariable,
		testDefs...,
	)
}

func TestVariableValidation_EKS(t *testing.T) {
	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.ClusterConfigVariableName,
		new(v1alpha1.EKSClusterConfig{}.VariableSchema()),
		true,
		eksclusterconfig.NewVariable,
		testDefs...,
	)
}

func TestVariableValidation_Nutanix(t *testing.T) {
	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.ClusterConfigVariableName,
		new(v1alpha1.NutanixClusterConfig{}.VariableSchema()),
		true,
		nutanixclusterconfig.NewVariable,
		append(testDefs, nutanixFlowTestDefs...)...,
	)
}
