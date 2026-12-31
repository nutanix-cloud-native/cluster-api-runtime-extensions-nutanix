// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package kubeletconfiguration

import (
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	capxv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/github.com/nutanix-cloud-native/cluster-api-provider-nutanix/api/v1beta1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
	awsclusterconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/aws/clusterconfig"
	awsworkerconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/aws/workerconfig"
	dockerclusterconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/docker/clusterconfig"
	dockerworkerconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/docker/workerconfig"
	nutanixclusterconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/nutanix/clusterconfig"
	nutanixworkerconfig "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/nutanix/workerconfig"
)

func dockerClusterConfigWithKubelet(
	cfg *v1alpha1.KubeletConfiguration,
) v1alpha1.DockerClusterConfigSpec {
	return v1alpha1.DockerClusterConfigSpec{
		ControlPlane: &v1alpha1.DockerControlPlaneSpec{
			KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
				KubeletConfiguration: cfg,
			},
		},
	}
}

var testDefs = []capitest.VariableTestDef{
	{
		Name: "unset",
		Vals: v1alpha1.DockerClusterConfigSpec{},
	},
	{
		Name: "set with string resource quantities",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			KubeReserved: map[string]resource.Quantity{
				"cpu":    resource.MustParse("500m"),
				"memory": resource.MustParse("256Mi"),
			},
			SystemReserved: map[string]resource.Quantity{
				"cpu":    resource.MustParse("100m"),
				"memory": resource.MustParse("128Mi"),
			},
			ContainerLogMaxSize: new(resource.MustParse("50Mi")),
		}),
	},
	{
		Name: "set with all kubelet fields",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			MaxPods: new(int32(110)),
			KubeReserved: map[string]resource.Quantity{
				"cpu": resource.MustParse("500m"),
			},
			SystemReserved: map[string]resource.Quantity{
				"cpu": resource.MustParse("100m"),
			},
			EvictionHard: map[string]string{
				"memory.available": "100Mi",
			},
			EvictionSoft: map[string]string{
				"memory.available": "200Mi",
			},
			EvictionSoftGracePeriod: map[string]metav1.Duration{
				"memory.available": {Duration: 30 * time.Second},
			},
			ProtectKernelDefaults: new(true),
			TopologyManagerPolicy: ptr.To(v1alpha1.TopologyManagerPolicyNone),
			CPUManagerPolicy:      ptr.To(v1alpha1.CPUManagerPolicyStatic),
			MemoryManagerPolicy:   ptr.To(v1alpha1.MemoryManagerPolicyNone),
			PodPidsLimit:          new(int64(4096)),
			ContainerLogMaxSize:   new(resource.MustParse("10Mi")),
			ContainerLogMaxFiles:  new(int32(5)),
			ImageMinimumGCAge:     &metav1.Duration{Duration: 15 * time.Minute},
			ImageMaximumGCAge:     &metav1.Duration{Duration: 48 * time.Hour},
			MaxParallelImagePulls: new(int32(5)),
			ShutdownGracePeriod:   &metav1.Duration{Duration: 60 * time.Second},
			ShutdownGracePeriodCriticalPods: &metav1.Duration{
				Duration: 10 * time.Second,
			},
			SeccompDefault: new(true),
			EnforceNodeAllocatable: []v1alpha1.EnforceNodeAllocatableOption{
				v1alpha1.EnforceNodeAllocatablePods,
				v1alpha1.EnforceNodeAllocatableSystemReservedCompressible,
				v1alpha1.EnforceNodeAllocatableKubeReservedCompressible,
			},
		}),
	},
	{
		Name: "seccompDefault set",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			SeccompDefault: new(true),
		}),
	},
	{
		Name: "suffixless string quantity in kubeReserved",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			KubeReserved: map[string]resource.Quantity{
				"cpu": resource.MustParse("2"),
			},
		}),
	},
	{
		Name: "suffixless string quantity in containerLogMaxSize",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ContainerLogMaxSize: new(resource.MustParse("50")),
		}),
	},
	{
		Name: "bare integer in kubeReserved rejected by string-only schema",
		Vals: map[string]any{
			"controlPlane": map[string]any{
				"kubeletConfiguration": map[string]any{
					"kubeReserved": map[string]any{
						"cpu": 2,
					},
				},
			},
		},
		ExpectError: true,
	},
	{
		Name: "bare integer in containerLogMaxSize rejected by string-only schema",
		Vals: map[string]any{
			"controlPlane": map[string]any{
				"kubeletConfiguration": map[string]any{
					"containerLogMaxSize": 50,
				},
			},
		},
		ExpectError: true,
	},
	{
		Name: "invalid maxPods below minimum",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			MaxPods: new(int32(10)),
		}),
		ExpectError: true,
	},
	{
		Name: "invalid podPidsLimit below minimum",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			PodPidsLimit: new(int64(500)),
		}),
		ExpectError: true,
	},
	{
		Name: "invalid podPidsLimit above maximum",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			PodPidsLimit: new(int64(20000)),
		}),
		ExpectError: true,
	},
	{
		Name: "invalid kubeReserved key",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			KubeReserved: map[string]resource.Quantity{
				"gpu": resource.MustParse("1"),
			},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid systemReserved key",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			SystemReserved: map[string]resource.Quantity{
				"gpu": resource.MustParse("1"),
			},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid evictionHard key",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			EvictionHard: map[string]string{
				"invalid.signal": "100Mi",
			},
		}),
		ExpectError: true,
	},
	{
		Name: "imageGCHighThresholdPercent must be greater than low",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageGCHighThresholdPercent: new(int32(70)),
			ImageGCLowThresholdPercent:  new(int32(80)),
		}),
		ExpectError: true,
	},
	{
		Name: "valid imageMaximumGCAge alone",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMaximumGCAge: &metav1.Duration{Duration: 48 * time.Hour},
		}),
	},
	{
		Name: "valid imageMaximumGCAge disabled with 0s",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMaximumGCAge: &metav1.Duration{Duration: 0},
		}),
	},
	{
		Name: "valid imageMinimumGCAge lowered below 2m with greater imageMaximumGCAge",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMinimumGCAge: &metav1.Duration{Duration: 30 * time.Second},
			ImageMaximumGCAge: &metav1.Duration{Duration: time.Minute},
		}),
	},
	{
		Name: "invalid imageMinimumGCAge zero",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMinimumGCAge: &metav1.Duration{Duration: 0},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid imageMinimumGCAge negative",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMinimumGCAge: &metav1.Duration{Duration: -time.Minute},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid imageMaximumGCAge negative",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMaximumGCAge: &metav1.Duration{Duration: -time.Minute},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid imageMaximumGCAge less than default 2m imageMinimumGCAge",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMaximumGCAge: &metav1.Duration{Duration: time.Minute},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid imageMaximumGCAge equal to default 2m imageMinimumGCAge",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMaximumGCAge: &metav1.Duration{Duration: 2 * time.Minute},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid imageMaximumGCAge less than explicit imageMinimumGCAge",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			ImageMinimumGCAge: &metav1.Duration{Duration: 30 * time.Minute},
			ImageMaximumGCAge: &metav1.Duration{Duration: 15 * time.Minute},
		}),
		ExpectError: true,
	},
	{
		Name: "invalid imageMaximumGCAge non-Go duration unit 2d",
		Vals: map[string]any{
			"controlPlane": map[string]any{
				"kubeletConfiguration": map[string]any{
					"imageMaximumGCAge": "2d",
				},
			},
		},
		ExpectError: true,
	},
	{
		Name: "invalid imageMinimumGCAge exceeding maxLength 64",
		Vals: map[string]any{
			"controlPlane": map[string]any{
				"kubeletConfiguration": map[string]any{
					"imageMinimumGCAge": strings.Repeat("0", 62) + "15m",
				},
			},
		},
		ExpectError: true,
	},
	{
		Name: "invalid imageMaximumGCAge exceeding maxLength 64",
		Vals: map[string]any{
			"controlPlane": map[string]any{
				"kubeletConfiguration": map[string]any{
					"imageMaximumGCAge": strings.Repeat("0", 62) + "48h",
				},
			},
		},
		ExpectError: true,
	},
	{
		Name: "system-reserved and system-reserved-compressible mutually exclusive",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			EnforceNodeAllocatable: []v1alpha1.EnforceNodeAllocatableOption{
				v1alpha1.EnforceNodeAllocatableSystemReserved,
				v1alpha1.EnforceNodeAllocatableSystemReservedCompressible,
			},
		}),
		ExpectError: true,
	},
	{
		Name: "kube-reserved and kube-reserved-compressible mutually exclusive",
		Vals: dockerClusterConfigWithKubelet(&v1alpha1.KubeletConfiguration{
			EnforceNodeAllocatable: []v1alpha1.EnforceNodeAllocatableOption{
				v1alpha1.EnforceNodeAllocatableKubeReserved,
				v1alpha1.EnforceNodeAllocatableKubeReservedCompressible,
			},
		}),
		ExpectError: true,
	},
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

func TestVariableValidation_AWS(t *testing.T) {
	awsTestDefs := make([]capitest.VariableTestDef, len(testDefs))
	for i, td := range testDefs {
		awsTestDefs[i] = capitest.VariableTestDef{
			Name:        td.Name,
			ExpectError: td.ExpectError,
		}
		if dockerSpec, ok := td.Vals.(v1alpha1.DockerClusterConfigSpec); ok {
			kubeadmNodeSpec := v1alpha1.KubeadmNodeSpec{}
			if dockerSpec.ControlPlane != nil {
				kubeadmNodeSpec = dockerSpec.ControlPlane.KubeadmNodeSpec
			}
			awsTestDefs[i].Vals = v1alpha1.AWSClusterConfigSpec{
				ControlPlane: &v1alpha1.AWSControlPlaneSpec{
					AWS: &v1alpha1.AWSControlPlaneNodeSpec{
						InstanceType: "t3.medium",
					},
					KubeadmNodeSpec: kubeadmNodeSpec,
				},
			}
		} else {
			awsTestDefs[i].Vals = td.Vals
		}
	}

	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.ClusterConfigVariableName,
		new(v1alpha1.AWSClusterConfig{}.VariableSchema()),
		true,
		awsclusterconfig.NewVariable,
		awsTestDefs...,
	)
}

func TestVariableValidation_Nutanix(t *testing.T) {
	nutanixTestDefs := make([]capitest.VariableTestDef, len(testDefs))
	for i, td := range testDefs {
		nutanixTestDefs[i] = capitest.VariableTestDef{
			Name:        td.Name,
			ExpectError: td.ExpectError,
		}
		if dockerSpec, ok := td.Vals.(v1alpha1.DockerClusterConfigSpec); ok {
			kubeadmNodeSpec := v1alpha1.KubeadmNodeSpec{}
			if dockerSpec.ControlPlane != nil {
				kubeadmNodeSpec = dockerSpec.ControlPlane.KubeadmNodeSpec
			}
			nutanixTestDefs[i].Vals = v1alpha1.NutanixClusterConfigSpec{
				ControlPlane: &v1alpha1.NutanixControlPlaneSpec{
					Nutanix: &v1alpha1.NutanixControlPlaneNodeSpec{
						MachineDetails: v1alpha1.NutanixMachineDetails{
							BootType:       capxv1.NutanixBootTypeLegacy,
							VCPUSockets:    2,
							VCPUsPerSocket: 1,
							Image: &capxv1.NutanixResourceIdentifier{
								Type: capxv1.NutanixIdentifierName,
								Name: new("fake-image"),
							},
							Cluster: &capxv1.NutanixResourceIdentifier{
								Type: capxv1.NutanixIdentifierName,
								Name: new("fake-pe-cluster"),
							},
							MemorySize:     resource.MustParse("8Gi"),
							SystemDiskSize: resource.MustParse("40Gi"),
							Subnets: []capxv1.NutanixResourceIdentifier{
								{
									Type: capxv1.NutanixIdentifierName,
									Name: new("fake-subnet"),
								},
							},
						},
					},
					KubeadmNodeSpec: kubeadmNodeSpec,
				},
			}
		} else {
			nutanixTestDefs[i].Vals = td.Vals
		}
	}

	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.ClusterConfigVariableName,
		new(v1alpha1.NutanixClusterConfig{}.VariableSchema()),
		true,
		nutanixclusterconfig.NewVariable,
		nutanixTestDefs...,
	)
}

func workerTestDefsFromClusterTestDefs[T any](
	wrap func(v1alpha1.KubeadmNodeSpec) T,
) []capitest.VariableTestDef {
	out := make([]capitest.VariableTestDef, 0, len(testDefs))
	for _, td := range testDefs {
		dockerSpec, ok := td.Vals.(v1alpha1.DockerClusterConfigSpec)
		if !ok {
			if cpMap, okMap := td.Vals.(map[string]any)["controlPlane"].(map[string]any); okMap {
				out = append(out, capitest.VariableTestDef{
					Name:        td.Name,
					Vals:        cpMap,
					ExpectError: td.ExpectError,
				})
			}
			continue
		}
		var kubeadmNodeSpec v1alpha1.KubeadmNodeSpec
		if dockerSpec.ControlPlane != nil {
			kubeadmNodeSpec = dockerSpec.ControlPlane.KubeadmNodeSpec
		}
		out = append(out, capitest.VariableTestDef{
			Name:        td.Name,
			Vals:        wrap(kubeadmNodeSpec),
			ExpectError: td.ExpectError,
		})
	}
	return out
}

func TestWorkerVariableValidation_Docker(t *testing.T) {
	defs := workerTestDefsFromClusterTestDefs(func(k v1alpha1.KubeadmNodeSpec) v1alpha1.DockerWorkerNodeConfigSpec {
		return v1alpha1.DockerWorkerNodeConfigSpec{KubeadmNodeSpec: k}
	})
	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.WorkerConfigVariableName,
		new(v1alpha1.DockerWorkerNodeConfig{}.VariableSchema()),
		false,
		dockerworkerconfig.NewVariable,
		defs...,
	)
}

func TestWorkerVariableValidation_AWS(t *testing.T) {
	defs := workerTestDefsFromClusterTestDefs(func(k v1alpha1.KubeadmNodeSpec) v1alpha1.AWSWorkerNodeConfigSpec {
		return v1alpha1.AWSWorkerNodeConfigSpec{KubeadmNodeSpec: k}
	})
	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.WorkerConfigVariableName,
		new(v1alpha1.AWSWorkerNodeConfig{}.VariableSchema()),
		false,
		awsworkerconfig.NewVariable,
		defs...,
	)
}

func TestWorkerVariableValidation_Nutanix(t *testing.T) {
	defs := workerTestDefsFromClusterTestDefs(func(k v1alpha1.KubeadmNodeSpec) v1alpha1.NutanixWorkerNodeConfigSpec {
		return v1alpha1.NutanixWorkerNodeConfigSpec{KubeadmNodeSpec: k}
	})
	capitest.ValidateDiscoverVariables(
		t,
		v1alpha1.WorkerConfigVariableName,
		new(v1alpha1.NutanixWorkerNodeConfig{}.VariableSchema()),
		false,
		nutanixworkerconfig.NewVariable,
		defs...,
	)
}
