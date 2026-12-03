// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cilium

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/cluster-api/util/test/builder"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	carenv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/config"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
)

func Test_templateValues(t *testing.T) {
	tests := []struct {
		name                           string
		cluster                        func(t *testing.T) *clusterv1.Cluster
		expectedRenderedValuesTemplate string
	}{
		{
			name: "EKS cluster with https prefix in controlPlaneEndpoint.Host",
			cluster: func(t *testing.T) *clusterv1.Cluster {
				return createTestCluster(
					t,
					"test-eks-cluster",
					"test-namespace",
					"eks",
					"https://test.eks.amazonaws.com",
					443,
				)
			},
			expectedRenderedValuesTemplate: expectedCiliumTemplateForEKS,
		},
		{
			name: "Non-EKS (Nutanix) cluster (should set ipam mode to kubernetes)",
			cluster: func(t *testing.T) *clusterv1.Cluster {
				return createTestCluster(t,
					"test-cluster",
					"test-namespace",
					"nutanix",
					"192.168.1.100",
					6443)
			},
			expectedRenderedValuesTemplate: expectedCiliumTemplateForNutanix,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := templateValues(tt.cluster(t), ciliumTemplate)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedRenderedValuesTemplate, got)
		})
	}
}

func Test_templateValues_TrimPrefixFunction(t *testing.T) {
	tests := []struct {
		name           string
		inputHost      string
		expectedOutput string
	}{
		{
			name:           "trim https prefix",
			inputHost:      "https://api.example.com",
			expectedOutput: "api.example.com",
		},
		{
			name:           "no prefix to trim",
			inputHost:      "api.example.com",
			expectedOutput: "api.example.com",
		},
		{
			name:           "trim https prefix with port",
			inputHost:      "https://api.example.com:8443",
			expectedOutput: "api.example.com:8443",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := createTestCluster(t, "test-cluster", "test-namespace", "eks", tt.inputHost, 443)

			template := `k8sServiceHost: "{{ trimPrefix .ControlPlaneEndpoint.Host "https://" }}"`
			expected := `k8sServiceHost: "` + tt.expectedOutput + `"`

			got, err := templateValues(cluster, template)
			require.NoError(t, err)
			assert.Equal(t, expected, got)
		})
	}
}

func Test_preflightTemplateValues(t *testing.T) {
	tests := []struct {
		name                           string
		cluster                        func(t *testing.T) *clusterv1.Cluster
		expectedRenderedValuesTemplate string
	}{
		{
			name: "preflight with kube-proxy replacement enabled",
			cluster: func(t *testing.T) *clusterv1.Cluster {
				return createTestClusterForPreflight(t, "test-cluster", "test-namespace", "192.168.1.100", 6443, true)
			},
			expectedRenderedValuesTemplate: expectedPreflightWithKubeProxyReplacement,
		},
		{
			name: "preflight with kube-proxy replacement disabled",
			cluster: func(t *testing.T) *clusterv1.Cluster {
				return createTestClusterForPreflight(t, "test-cluster", "test-namespace", "192.168.1.100", 6443, false)
			},
			expectedRenderedValuesTemplate: expectedPreflightWithoutKubeProxyReplacement,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := preflightTemplateValues(tt.cluster(t), preflightTemplate)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedRenderedValuesTemplate, got)
		})
	}
}

// createTestCluster creates a test EKS cluster using ClusterBuilder
func createTestCluster(t *testing.T, name, namespace, provider, host string, port int32) *clusterv1.Cluster {
	// Create cluster config with kube-proxy disabled
	clusterConfigSpec := &apivariables.ClusterConfigSpec{
		KubeProxy: &carenv1.KubeProxy{
			Mode: carenv1.KubeProxyModeDisabled,
		},
	}

	// Marshal cluster config to cluster variable
	variable, err := apivariables.MarshalToClusterVariable(carenv1.ClusterConfigVariableName, clusterConfigSpec)
	if err != nil {
		t.Fatalf("failed to marshal cluster config to cluster variable: %v", err)
	}

	topology := &clusterv1.Topology{
		ClassRef:  clusterv1.ClusterClassRef{Name: "test-cluster-class"},
		Version:   "v1.29.0",
		Variables: []clusterv1.ClusterVariable{*variable},
	}

	cluster := builder.Cluster(namespace, name).
		WithLabels(map[string]string{
			clusterv1.ProviderNameLabel: provider,
		}).
		WithTopology(topology).
		Build()

	// Set ControlPlaneEndpoint after building since ClusterBuilder doesn't support it
	cluster.Spec.ControlPlaneEndpoint = clusterv1.APIEndpoint{
		Host: host,
		Port: port,
	}

	return cluster
}

// createTestClusterForPreflight creates a cluster for preflight template tests.
// When kubeProxyDisabled is true, kube-proxy replacement is enabled and preflight output includes k8sServiceHost/k8sServicePort.
func createTestClusterForPreflight(
	t *testing.T,
	name, namespace, host string,
	port int32,
	kubeProxyDisabled bool,
) *clusterv1.Cluster {
	clusterConfigSpec := &apivariables.ClusterConfigSpec{}
	if kubeProxyDisabled {
		clusterConfigSpec.KubeProxy = &carenv1.KubeProxy{
			Mode: carenv1.KubeProxyModeDisabled,
		}
	}

	variable, err := apivariables.MarshalToClusterVariable(carenv1.ClusterConfigVariableName, clusterConfigSpec)
	if err != nil {
		t.Fatalf("failed to marshal cluster config to cluster variable: %v", err)
	}

	topology := &clusterv1.Topology{
		ClassRef:  clusterv1.ClusterClassRef{Name: "test-cluster-class"},
		Version:   "v1.29.0",
		Variables: []clusterv1.ClusterVariable{*variable},
	}

	cluster := builder.Cluster(namespace, name).
		WithTopology(topology).
		Build()

	cluster.Spec.ControlPlaneEndpoint = clusterv1.APIEndpoint{
		Host: host,
		Port: port,
	}

	return cluster
}

func Test_skipCiliumPreflight(t *testing.T) {
	tests := []struct {
		name    string
		cluster *clusterv1.Cluster
		want    bool
	}{
		{
			name:    "no annotations",
			cluster: builder.Cluster("ns", "cluster1").Build(),
			want:    false,
		},
		{
			name: "annotation set to true",
			cluster: builder.Cluster("ns", "cluster1").
				WithAnnotations(map[string]string{carenv1.SkipCiliumPreflightAnnotationKey: "true"}).
				Build(),
			want: true,
		},
		{
			name: "annotation set to 1",
			cluster: builder.Cluster("ns", "cluster1").
				WithAnnotations(map[string]string{carenv1.SkipCiliumPreflightAnnotationKey: "1"}).
				Build(),
			want: true,
		},
		{
			name: "annotation set to false",
			cluster: builder.Cluster("ns", "cluster1").
				WithAnnotations(map[string]string{carenv1.SkipCiliumPreflightAnnotationKey: "false"}).
				Build(),
			want: false,
		},
		{
			name: "annotation present but empty",
			cluster: builder.Cluster("ns", "cluster1").
				WithAnnotations(map[string]string{carenv1.SkipCiliumPreflightAnnotationKey: ""}).
				Build(),
			want: false,
		},
		{
			name: "annotation set to invalid value",
			cluster: builder.Cluster("ns", "cluster1").
				WithAnnotations(map[string]string{carenv1.SkipCiliumPreflightAnnotationKey: "invalid"}).
				Build(),
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := skipCiliumPreflight(tt.cluster)
			assert.Equal(t, tt.want, got, "skipCiliumPreflight() = %v, want %v", got, tt.want)
		})
	}
}

func TestValidateNonExclusiveCNIForMultus(t *testing.T) {
	t.Parallel()

	require.NoError(t, ValidateNonExclusiveCNIForMultus("cni:\n  exclusive: false\n", "ns", "cilium-cm"))

	err := ValidateNonExclusiveCNIForMultus("ipam:\n  mode: kubernetes\n", "ns", "cilium-cm")
	require.ErrorContains(t, err, "ns/cilium-cm")
	require.ErrorContains(t, err, "'cni.exclusive: false'")

	err = ValidateNonExclusiveCNIForMultus("cni:\n  exclusive: true\n", "ns", "cilium-cm")
	require.ErrorContains(t, err, "'cni.exclusive: false'")
}

func TestCiliumCNI_RejectsExclusiveCNIConfigMapWhenMultusActive(t *testing.T) {
	t.Parallel()

	newScheme := func() *runtime.Scheme {
		s := runtime.NewScheme()
		utilruntime.Must(clientgoscheme.AddToScheme(s))
		utilruntime.Must(clusterv1.AddToScheme(s))
		utilruntime.Must(caaphv1.AddToScheme(s))
		return s
	}

	helmCfgCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-helm-addons-config",
			Namespace: "default",
		},
		Data: map[string]string{
			string(config.Cilium): "ChartName: cilium\nChartVersion: 1.18.0\nRepositoryURL: https://helm.cilium.io\n",
		},
	}
	badCiliumCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "custom-cilium-values",
			Namespace: "test-ns",
		},
		Data: map[string]string{
			"values.yaml": "ipam:\n  mode: kubernetes\n",
		},
	}

	t.Run("explicit Multus rejects missing cni.exclusive false at runtime", func(t *testing.T) {
		t.Parallel()
		spec := &apivariables.ClusterConfigSpec{
			Addons: &apivariables.Addons{
				CNI: &carenv1.CNI{
					Provider: carenv1.CNIProviderCilium,
					GenericCNI: carenv1.GenericCNI{
						Strategy: carenv1.AddonStrategyHelmAddon,
						AddonConfig: carenv1.AddonConfig{
							Values: &carenv1.AddonValues{
								SourceRef: &carenv1.ValuesReference{
									Kind: "ConfigMap",
									Name: badCiliumCM.Name,
								},
							},
						},
						Multus: &carenv1.Multus{},
					},
				},
			},
		}
		variable, err := apivariables.MarshalToClusterVariable(carenv1.ClusterConfigVariableName, spec)
		require.NoError(t, err)

		cluster := builder.Cluster("test-ns", "workload-1").
			WithLabels(map[string]string{clusterv1.ProviderNameLabel: "docker"}).
			WithAnnotations(map[string]string{carenv1.ClusterUUIDAnnotationKey: "uuid-1"}).
			WithTopology(&clusterv1.Topology{
				ClassRef:  clusterv1.ClusterClassRef{Name: "quick-start"},
				Version:   "v1.35.0",
				Variables: []clusterv1.ClusterVariable{*variable},
			}).
			Build()

		cl := fake.NewClientBuilder().
			WithScheme(newScheme()).
			WithObjects(helmCfgCM.DeepCopy(), badCiliumCM.DeepCopy(), cluster.DeepCopy()).
			Build()
		globalOpts := options.NewGlobalOptions()
		cfg := &CNIConfig{GlobalOptions: globalOpts}
		getter := config.NewHelmChartGetterFromConfigMap("default-helm-addons-config", "default", cl)
		handler := New(cl, cfg, getter)

		resp := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
		handler.AfterControlPlaneInitialized(context.Background(), &runtimehooksv1.AfterControlPlaneInitializedRequest{
			Cluster: *cluster,
		}, resp)
		assert.Equal(t, runtimehooksv1.ResponseStatusFailure, resp.Status)
		assert.Contains(t, resp.Message, "'cni.exclusive: false'")
	})

	t.Run("brownfield Nutanix Multus rejects missing cni.exclusive false at runtime", func(t *testing.T) {
		t.Parallel()
		spec := &apivariables.ClusterConfigSpec{
			Addons: &apivariables.Addons{
				CNI: &carenv1.CNI{
					Provider: carenv1.CNIProviderCilium,
					GenericCNI: carenv1.GenericCNI{
						Strategy: carenv1.AddonStrategyHelmAddon,
						AddonConfig: carenv1.AddonConfig{
							Values: &carenv1.AddonValues{
								SourceRef: &carenv1.ValuesReference{
									Kind: "ConfigMap",
									Name: badCiliumCM.Name,
								},
							},
						},
					},
				},
			},
		}
		variable, err := apivariables.MarshalToClusterVariable(carenv1.ClusterConfigVariableName, spec)
		require.NoError(t, err)

		cluster := builder.Cluster("test-ns", "workload-bf").
			WithLabels(map[string]string{clusterv1.ProviderNameLabel: "nutanix"}).
			WithAnnotations(map[string]string{carenv1.ClusterUUIDAnnotationKey: "uuid-bf"}).
			WithTopology(&clusterv1.Topology{
				ClassRef:  clusterv1.ClusterClassRef{Name: "quick-start"},
				Version:   "v1.35.0",
				Variables: []clusterv1.ClusterVariable{*variable},
			}).
			Build()
		brownfieldHCP := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "multus-uuid-bf",
				Namespace: "test-ns",
			},
		}

		cl := fake.NewClientBuilder().
			WithScheme(newScheme()).
			WithObjects(helmCfgCM.DeepCopy(), badCiliumCM.DeepCopy(), cluster.DeepCopy(), brownfieldHCP).
			Build()
		globalOpts := options.NewGlobalOptions()
		cfg := &CNIConfig{GlobalOptions: globalOpts}
		getter := config.NewHelmChartGetterFromConfigMap("default-helm-addons-config", "default", cl)
		handler := New(cl, cfg, getter)

		resp := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
		handler.AfterControlPlaneInitialized(context.Background(), &runtimehooksv1.AfterControlPlaneInitializedRequest{
			Cluster: *cluster,
		}, resp)
		assert.Equal(t, runtimehooksv1.ResponseStatusFailure, resp.Status)
		assert.Contains(t, resp.Message, "'cni.exclusive: false'")
	})
}

const (
	// the template value is sourced from the Cilium values template in the project's helm chart
	ciliumTemplate = `
{{- if eq .Provider "eks" }}
ipam:
  mode: eni
{{- else }}
ipam:
  mode: kubernetes
{{- end }}

{{- if .EnableKubeProxyReplacement }}
kubeProxyReplacement: true
{{- end }}
k8sServiceHost: "{{ trimPrefix .ControlPlaneEndpoint.Host "https://" }}"
k8sServicePort: "{{ .ControlPlaneEndpoint.Port }}"
{{- if eq .Provider "eks" }}
enableIPv4Masquerade: false
eni:
  enabled: true
  awsReleaseExcessIPs: true
routingMode: native
endpointRoutes:
  enabled: true
{{- end }}
`
	expectedCiliumTemplateForEKS = `
ipam:
  mode: eni
kubeProxyReplacement: true
k8sServiceHost: "test.eks.amazonaws.com"
k8sServicePort: "443"
enableIPv4Masquerade: false
eni:
  enabled: true
  awsReleaseExcessIPs: true
routingMode: native
endpointRoutes:
  enabled: true
`

	expectedCiliumTemplateForNutanix = `
ipam:
  mode: kubernetes
kubeProxyReplacement: true
k8sServiceHost: "192.168.1.100"
k8sServicePort: "6443"
`

	// preflightTemplate from addons/cni/cilium/preflight-values-template.yaml
	preflightTemplate = `
agent: false
operator:
  enabled: false
preflight:
  enabled: true
  envoy:
    image:
      useDigest: false
  image:
    useDigest: false
{{- if .EnableKubeProxyReplacement }}
k8sServiceHost: "{{ trimPrefix .ControlPlaneEndpoint.Host "https://" }}"
k8sServicePort: "{{ .ControlPlaneEndpoint.Port }}"
{{- end }}
`

	expectedPreflightWithKubeProxyReplacement = `
agent: false
operator:
  enabled: false
preflight:
  enabled: true
  envoy:
    image:
      useDigest: false
  image:
    useDigest: false
k8sServiceHost: "192.168.1.100"
k8sServicePort: "6443"
`

	expectedPreflightWithoutKubeProxyReplacement = `
agent: false
operator:
  enabled: false
preflight:
  enabled: true
  envoy:
    image:
      useDigest: false
  image:
    useDigest: false
`
)
