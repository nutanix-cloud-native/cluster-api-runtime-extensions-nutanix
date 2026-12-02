// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"encoding/json"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionv1 "k8s.io/api/admission/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clusterv1beta2 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
)

var _ = Describe("KubeletConfigurationValidator", func() {
	var (
		validator *kubeletConfigurationValidator
		decoder   admission.Decoder
		scheme    *runtime.Scheme
	)

	BeforeEach(func() {
		scheme = runtime.NewScheme()
		Expect(clusterv1beta2.AddToScheme(scheme)).To(Succeed())
		Expect(v1alpha1.AddToScheme(scheme)).To(Succeed())

		decoder = admission.NewDecoder(scheme)
	})

	Context("cpuManagerPolicy=static without CPU reservation", func() {
		It("should reject", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				CPUManagerPolicy: ptrOf(v1alpha1.CPUManagerPolicyStatic),
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"cpuManagerPolicy 'static' requires CPU reservation in systemReserved or kubeReserved",
			))
		})
	})

	Context("cpuManagerPolicy=static with CPU in systemReserved", func() {
		It("should accept", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				CPUManagerPolicy: ptrOf(v1alpha1.CPUManagerPolicyStatic),
				SystemReserved: map[string]resource.Quantity{
					"cpu": resource.MustParse("100m"),
				},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})
	})

	Context("cpuManagerPolicy=static with CPU in kubeReserved", func() {
		It("should accept", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				CPUManagerPolicy: ptrOf(v1alpha1.CPUManagerPolicyStatic),
				KubeReserved: map[string]resource.Quantity{
					"cpu": resource.MustParse("500m"),
				},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})
	})

	Context("evictionHard with invalid value", func() {
		It("should reject", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				EvictionHard: map[string]string{
					"memory.available": "invalid",
				},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring("invalid eviction threshold value"))
		})
	})

	Context("evictionHard with valid percentage", func() {
		It("should accept", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				EvictionHard: map[string]string{
					"memory.available": "10%",
				},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})
	})

	Context("evictionHard with valid quantity", func() {
		It("should accept", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				EvictionHard: map[string]string{
					"memory.available": "100Mi",
				},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})
	})

	Context("automaticReservations combined with kubeReserved", func() {
		It("should reject", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				AutomaticReservations: &v1alpha1.AutomaticReservations{
					Profile: v1alpha1.ReservationProfileCapacityTiered,
				},
				KubeReserved: map[string]resource.Quantity{
					"cpu": resource.MustParse("500m"),
				},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"automaticReservations cannot be combined with",
			))
		})
	})

	Context("automaticReservations alone", func() {
		It("should accept", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				AutomaticReservations: &v1alpha1.AutomaticReservations{
					Profile: v1alpha1.ReservationProfileCapacityTiered,
				},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})
	})

	Context("both maxParallelImagePullsPerNode and kubeletConfiguration.maxParallelImagePulls set", func() {
		It("should allow with warning", func() {
			clusterConfig := &variables.ClusterConfigSpec{
				KubeadmClusterConfigSpec: v1alpha1.KubeadmClusterConfigSpec{
					MaxParallelImagePullsPerNode: new(int32(4)), //nolint:staticcheck // testing deprecated field
				},
				ControlPlane: &variables.ControlPlaneSpec{
					KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
						KubeletConfiguration: &v1alpha1.KubeletConfiguration{
							MaxParallelImagePulls: new(int32(8)),
						},
					},
				},
			}
			clusterConfigRaw, err := json.Marshal(clusterConfig)
			Expect(err).NotTo(HaveOccurred())

			cluster := &clusterv1beta2.Cluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cluster",
					Namespace: "test-namespace",
				},
				Spec: clusterv1beta2.ClusterSpec{
					Topology: clusterv1beta2.Topology{
						ClassRef: clusterv1beta2.ClusterClassRef{
							Name: "test-class",
						},
						Version: "v1.30.0",
						Variables: []clusterv1beta2.ClusterVariable{
							{
								Name:  v1alpha1.ClusterConfigVariableName,
								Value: apiextensionsv1.JSON{Raw: clusterConfigRaw},
							},
						},
					},
				},
			}
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
			Expect(resp.Warnings).To(ContainElement(
				ContainSubstring("maxParallelImagePullsPerNode will be ignored"),
			))
		})
	})

	Context("cpuManagerPolicy=static in control plane override without CPU reservation", func() {
		It("should reject", func() {
			clusterConfig := &variables.ClusterConfigSpec{
				ControlPlane: &variables.ControlPlaneSpec{
					KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
						KubeletConfiguration: &v1alpha1.KubeletConfiguration{
							CPUManagerPolicy: ptrOf(v1alpha1.CPUManagerPolicyStatic),
						},
					},
				},
			}
			clusterConfigRaw, err := json.Marshal(clusterConfig)
			Expect(err).NotTo(HaveOccurred())

			cluster := &clusterv1beta2.Cluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cluster",
					Namespace: "test-namespace",
				},
				Spec: clusterv1beta2.ClusterSpec{
					Topology: clusterv1beta2.Topology{
						ClassRef: clusterv1beta2.ClusterClassRef{
							Name: "test-class",
						},
						Version: "v1.30.0",
						Variables: []clusterv1beta2.ClusterVariable{
							{
								Name:  v1alpha1.ClusterConfigVariableName,
								Value: apiextensionsv1.JSON{Raw: clusterConfigRaw},
							},
						},
					},
				},
			}
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"clusterConfig.controlPlane.kubeletConfiguration",
			))
		})
	})

	Context("workerConfig in machineDeployment override", func() {
		clusterConfig := &variables.ClusterConfigSpec{}

		It("should reject when cpuManagerPolicy=static has no CPU reservation", func() {
			workerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						CPUManagerPolicy: ptrOf(v1alpha1.CPUManagerPolicyStatic),
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				nil,
				map[string]*variables.WorkerNodeConfigSpec{
					"md-0": workerConfig,
				},
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				`workers.machineDeployments["md-0"].variables.overrides[workerConfig].kubeletConfiguration`,
			))
			Expect(resp.Result.Message).To(ContainSubstring(
				"cpuManagerPolicy 'static' requires CPU reservation in systemReserved or kubeReserved",
			))
		})

		It("should accept when cpuManagerPolicy=static has CPU in systemReserved", func() {
			workerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						CPUManagerPolicy: ptrOf(v1alpha1.CPUManagerPolicyStatic),
						SystemReserved: map[string]resource.Quantity{
							"cpu": resource.MustParse("200m"),
						},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				nil,
				map[string]*variables.WorkerNodeConfigSpec{
					"md-0": workerConfig,
				},
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})

		It("should reject invalid eviction threshold value", func() {
			workerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						EvictionHard: map[string]string{
							"memory.available": "bad-threshold",
						},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				nil,
				map[string]*variables.WorkerNodeConfigSpec{
					"md-0": workerConfig,
				},
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				`workers.machineDeployments["md-0"].variables.overrides[workerConfig].kubeletConfiguration.evictionHard`,
			))
			Expect(resp.Result.Message).To(ContainSubstring("invalid eviction threshold value"))
		})

		It("should reject automaticReservations with kubeReserved", func() {
			workerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						AutomaticReservations: &v1alpha1.AutomaticReservations{
							Profile: v1alpha1.ReservationProfileCapacityTiered,
						},
						KubeReserved: map[string]resource.Quantity{
							"cpu": resource.MustParse("300m"),
						},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				nil,
				map[string]*variables.WorkerNodeConfigSpec{
					"md-0": workerConfig,
				},
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				`workers.machineDeployments["md-0"].variables.overrides[workerConfig].kubeletConfiguration`,
			))
			Expect(resp.Result.Message).To(ContainSubstring("automaticReservations cannot be combined with"))
		})

		It("should allow with warning when maxParallelImagePullsPerNode conflicts with worker override", func() {
			clusterConfig := &variables.ClusterConfigSpec{
				KubeadmClusterConfigSpec: v1alpha1.KubeadmClusterConfigSpec{
					MaxParallelImagePullsPerNode: new(int32(4)), //nolint:staticcheck // testing deprecated field
				},
			}
			workerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						MaxParallelImagePulls: new(int32(8)),
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				nil,
				map[string]*variables.WorkerNodeConfigSpec{
					"md-0": workerConfig,
				},
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
			Expect(resp.Warnings).To(ContainElement(
				ContainSubstring("maxParallelImagePullsPerNode will be ignored"),
			))
		})

		It("should reject imageMaximumGCAge <= imageMinimumGCAge on worker override", func() {
			workerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						ImageMinimumGCAge: &metav1.Duration{Duration: 30 * time.Minute},
						ImageMaximumGCAge: &metav1.Duration{Duration: 30 * time.Minute},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				nil,
				map[string]*variables.WorkerNodeConfigSpec{
					"md-0": workerConfig,
				},
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				`workers.machineDeployments["md-0"].variables.overrides[workerConfig].kubeletConfiguration`,
			))
			Expect(resp.Result.Message).To(ContainSubstring(
				"imageMaximumGCAge (30m0s) must be greater than imageMinimumGCAge (30m0s)",
			))
		})
	})

	Context("imageMinimumGCAge and imageMaximumGCAge validation", func() {
		It("should accept imageMaximumGCAge greater than default 2m imageMinimumGCAge", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				ImageMaximumGCAge: &metav1.Duration{Duration: 48 * time.Hour},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})

		It("should accept imageMaximumGCAge set to 0s (disabled)", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				ImageMaximumGCAge: &metav1.Duration{Duration: 0},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})

		It("should accept imageMinimumGCAge below 2m when imageMaximumGCAge is greater", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				ImageMinimumGCAge: &metav1.Duration{Duration: 30 * time.Second},
				ImageMaximumGCAge: &metav1.Duration{Duration: time.Minute},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})

		It("should reject imageMinimumGCAge set to 0s", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				ImageMinimumGCAge: &metav1.Duration{Duration: 0},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"clusterConfig.controlPlane.kubeletConfiguration.imageMinimumGCAge: must be greater than 0s",
			))
		})

		It("should reject negative imageMinimumGCAge", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				ImageMinimumGCAge: &metav1.Duration{Duration: -time.Minute},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"clusterConfig.controlPlane.kubeletConfiguration.imageMinimumGCAge: must be greater than 0s",
			))
		})

		It("should reject negative imageMaximumGCAge", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				ImageMaximumGCAge: &metav1.Duration{Duration: -time.Minute},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"clusterConfig.controlPlane.kubeletConfiguration.imageMaximumGCAge: must not be negative",
			))
		})

		It("should reject imageMaximumGCAge <= default 2m imageMinimumGCAge when imageMinimumGCAge is unset", func() {
			cfg := &v1alpha1.KubeletConfiguration{
				ImageMaximumGCAge: &metav1.Duration{Duration: time.Minute},
			}
			cluster := createClusterWithKubeletConfig(cfg)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"imageMaximumGCAge (1m0s) must be greater than default imageMinimumGCAge (2m0s)",
			))
		})
	})

	Context("default workerConfig.kubeletConfiguration", func() {
		clusterConfig := &variables.ClusterConfigSpec{}

		It("should reject imageMaximumGCAge <= imageMinimumGCAge with workerConfig path", func() {
			defaultWorkerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						ImageMinimumGCAge: &metav1.Duration{Duration: 30 * time.Minute},
						ImageMaximumGCAge: &metav1.Duration{Duration: 15 * time.Minute},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				defaultWorkerConfig,
				nil,
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"workerConfig.kubeletConfiguration: imageMaximumGCAge (15m0s) must be greater than imageMinimumGCAge (30m0s)",
			))
		})

		It("should reject imageMaximumGCAge <= default 2m when imageMinimumGCAge is unset", func() {
			defaultWorkerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						ImageMaximumGCAge: &metav1.Duration{Duration: time.Minute},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				defaultWorkerConfig,
				nil,
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"workerConfig.kubeletConfiguration: " +
					"imageMaximumGCAge (1m0s) must be greater than default imageMinimumGCAge (2m0s)",
			))
		})

		It("should accept valid imageMinimumGCAge and imageMaximumGCAge", func() {
			defaultWorkerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						ImageMinimumGCAge: &metav1.Duration{Duration: 15 * time.Minute},
						ImageMaximumGCAge: &metav1.Duration{Duration: 48 * time.Hour},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				clusterConfig,
				defaultWorkerConfig,
				nil,
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
		})
	})

	Context("workerConfig validation without clusterConfig variable", func() {
		It("should reject invalid default workerConfig.kubeletConfiguration when clusterConfig is omitted", func() {
			defaultWorkerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						ImageMinimumGCAge: &metav1.Duration{Duration: 0},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				nil,
				defaultWorkerConfig,
				nil,
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				"workerConfig.kubeletConfiguration.imageMinimumGCAge: must be greater than 0s",
			))
		})

		It("should reject invalid machineDeployment workerConfig override when clusterConfig is omitted", func() {
			workerOverride := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						ImageMinimumGCAge: &metav1.Duration{Duration: 30 * time.Minute},
						ImageMaximumGCAge: &metav1.Duration{Duration: 15 * time.Minute},
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				nil,
				nil,
				map[string]*variables.WorkerNodeConfigSpec{
					"md-0": workerOverride,
				},
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeFalse())
			Expect(resp.Result.Message).To(ContainSubstring(
				`workers.machineDeployments["md-0"].variables.overrides[workerConfig].kubeletConfiguration`,
			))
			Expect(resp.Result.Message).To(ContainSubstring(
				"imageMaximumGCAge (15m0s) must be greater than imageMinimumGCAge (30m0s)",
			))
		})

		It("should accept valid workerConfig with maxParallelImagePulls when clusterConfig is omitted", func() {
			defaultWorkerConfig := &variables.WorkerNodeConfigSpec{
				KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
					KubeletConfiguration: &v1alpha1.KubeletConfiguration{
						ImageMinimumGCAge:     &metav1.Duration{Duration: 15 * time.Minute},
						ImageMaximumGCAge:     &metav1.Duration{Duration: 48 * time.Hour},
						MaxParallelImagePulls: new(int32(8)),
					},
				},
			}
			cluster := createClusterWithWorkerConfigAndOverrides(
				nil,
				defaultWorkerConfig,
				nil,
			)
			req := createKubeletAdmissionRequest(cluster)

			client := fake.NewClientBuilder().WithScheme(scheme).Build()
			validator = NewKubeletConfigurationValidator(client, decoder)

			resp := validator.validate(context.Background(), req)
			Expect(resp.Allowed).To(BeTrue())
			Expect(resp.Warnings).To(BeEmpty())
		})
	})
})

//go:fix inline
func ptrOf[T any](v T) *T {
	return new(v)
}

func createClusterWithKubeletConfig(cfg *v1alpha1.KubeletConfiguration) *clusterv1beta2.Cluster {
	clusterConfig := &variables.ClusterConfigSpec{
		ControlPlane: &variables.ControlPlaneSpec{
			KubeadmNodeSpec: v1alpha1.KubeadmNodeSpec{
				KubeletConfiguration: cfg,
			},
		},
	}

	clusterConfigRaw, err := json.Marshal(clusterConfig)
	Expect(err).NotTo(HaveOccurred())

	return &clusterv1beta2.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-cluster",
			Namespace: "test-namespace",
		},
		Spec: clusterv1beta2.ClusterSpec{
			Topology: clusterv1beta2.Topology{
				ClassRef: clusterv1beta2.ClusterClassRef{
					Name: "test-class",
				},
				Version: "v1.30.0",
				Variables: []clusterv1beta2.ClusterVariable{
					{
						Name: v1alpha1.ClusterConfigVariableName,
						Value: apiextensionsv1.JSON{
							Raw: clusterConfigRaw,
						},
					},
				},
			},
		},
	}
}

func createKubeletAdmissionRequest(cluster *clusterv1beta2.Cluster) admission.Request {
	objRaw, err := json.Marshal(cluster)
	Expect(err).NotTo(HaveOccurred())
	return createKubeletAdmissionRequestRaw(objRaw)
}

func createKubeletAdmissionRequestRaw(objRaw []byte) admission.Request {
	return admission.Request{
		AdmissionRequest: admissionv1.AdmissionRequest{
			Operation: admissionv1.Create,
			Object: runtime.RawExtension{
				Raw: objRaw,
			},
			RequestKind: &metav1.GroupVersionKind{
				Group:   clusterv1beta2.GroupVersion.Group,
				Version: clusterv1beta2.GroupVersion.Version,
				Kind:    "Cluster",
			},
		},
	}
}

func createClusterWithWorkerConfigAndOverrides(
	clusterConfig *variables.ClusterConfigSpec,
	topLevelWorkerConfig *variables.WorkerNodeConfigSpec,
	workerOverrides map[string]*variables.WorkerNodeConfigSpec,
) *clusterv1beta2.Cluster {
	var clusterVars []clusterv1beta2.ClusterVariable

	if topLevelWorkerConfig != nil {
		workerConfigRaw, err := json.Marshal(topLevelWorkerConfig)
		Expect(err).NotTo(HaveOccurred())
		clusterVars = append(clusterVars, clusterv1beta2.ClusterVariable{
			Name:  v1alpha1.WorkerConfigVariableName,
			Value: apiextensionsv1.JSON{Raw: workerConfigRaw},
		})
	}

	mdOverrides := map[string][]clusterv1beta2.ClusterVariable{}
	for mdName, workerConfig := range workerOverrides {
		raw, err := json.Marshal(workerConfig)
		Expect(err).NotTo(HaveOccurred())
		mdOverrides[mdName] = []clusterv1beta2.ClusterVariable{
			{
				Name:  v1alpha1.WorkerConfigVariableName,
				Value: apiextensionsv1.JSON{Raw: raw},
			},
		}
	}

	return createClusterWithRawVariables(clusterConfig, clusterVars, mdOverrides)
}

func createClusterWithRawVariables(
	clusterConfig *variables.ClusterConfigSpec,
	topologyVariables []clusterv1beta2.ClusterVariable,
	mdOverrides map[string][]clusterv1beta2.ClusterVariable,
) *clusterv1beta2.Cluster {
	cluster := &clusterv1beta2.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-cluster",
			Namespace: "test-namespace",
		},
		Spec: clusterv1beta2.ClusterSpec{
			Topology: clusterv1beta2.Topology{
				ClassRef: clusterv1beta2.ClusterClassRef{
					Name: "test-class",
				},
				Version: "v1.30.0",
			},
		},
	}

	var vars []clusterv1beta2.ClusterVariable
	if clusterConfig != nil {
		clusterConfigRaw, err := json.Marshal(clusterConfig)
		Expect(err).NotTo(HaveOccurred())
		vars = append(vars, clusterv1beta2.ClusterVariable{
			Name:  v1alpha1.ClusterConfigVariableName,
			Value: apiextensionsv1.JSON{Raw: clusterConfigRaw},
		})
	}
	vars = append(vars, topologyVariables...)
	cluster.Spec.Topology.Variables = vars

	for mdName, overrides := range mdOverrides {
		cluster.Spec.Topology.Workers.MachineDeployments = append(
			cluster.Spec.Topology.Workers.MachineDeployments,
			clusterv1beta2.MachineDeploymentTopology{
				Name:  mdName,
				Class: "default-worker",
				Variables: clusterv1beta2.MachineDeploymentVariables{
					Overrides: overrides,
				},
			},
		)
	}

	if len(cluster.Spec.Topology.Workers.MachineDeployments) == 0 {
		cluster.Spec.Topology.Workers.MachineDeployments = append(
			cluster.Spec.Topology.Workers.MachineDeployments,
			clusterv1beta2.MachineDeploymentTopology{
				Name:  "md-0",
				Class: "default-worker",
			},
		)
	}

	return cluster
}
