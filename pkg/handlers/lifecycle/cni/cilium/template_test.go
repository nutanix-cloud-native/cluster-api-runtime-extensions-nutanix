// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cilium

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clusterv1beta2 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/test/builder"

	carenv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/asserttestdata"
)

func Test_templateValues(t *testing.T) {
	tests := []struct {
		name             string
		cluster          func(t *testing.T) *clusterv1beta2.Cluster
		expectedTestdata string
	}{
		{
			name: "EKS cluster with https prefix in controlPlaneEndpoint.Host",
			cluster: func(t *testing.T) *clusterv1beta2.Cluster {
				return createTestCluster(
					t,
					"test-eks-cluster",
					"test-namespace",
					"eks",
					"https://test.eks.amazonaws.com",
					443,
				)
			},
			expectedTestdata: "values_eks.yaml",
		},
		{
			name: "Non-EKS (Nutanix) cluster (should set ipam mode to kubernetes)",
			cluster: func(t *testing.T) *clusterv1beta2.Cluster {
				return createTestCluster(t,
					"test-cluster",
					"test-namespace",
					"nutanix",
					"192.168.1.100",
					6443)
			},
			expectedTestdata: "values_nutanix.yaml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := templateValues(tt.cluster(t), testCiliumValuesTemplate(t))
			require.NoError(t, err)
			asserttestdata.Assert(t, filepath.Join("testdata", tt.expectedTestdata), got)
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
		name             string
		cluster          func(t *testing.T) *clusterv1beta2.Cluster
		expectedTestdata string
	}{
		{
			name: "preflight with kube-proxy replacement enabled",
			cluster: func(t *testing.T) *clusterv1beta2.Cluster {
				return createTestClusterForPreflight(t, "test-cluster", "test-namespace", "192.168.1.100", 6443, true)
			},
			expectedTestdata: "preflight_values_kube_proxy_replacement_enabled.yaml",
		},
		{
			name: "preflight with kube-proxy replacement disabled",
			cluster: func(t *testing.T) *clusterv1beta2.Cluster {
				return createTestClusterForPreflight(t, "test-cluster", "test-namespace", "192.168.1.100", 6443, false)
			},
			expectedTestdata: "preflight_values_kube_proxy_replacement_disabled.yaml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := preflightTemplateValues(tt.cluster(t), testCiliumPreflightValuesTemplate(t))
			require.NoError(t, err)
			asserttestdata.Assert(t, filepath.Join("testdata", tt.expectedTestdata), got)
		})
	}
}

// createTestCluster creates a test EKS cluster using ClusterBuilder
func createTestCluster(t *testing.T, name, namespace, provider, host string, port int32) *clusterv1beta2.Cluster {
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

	topology := &clusterv1beta2.Topology{
		ClassRef:  clusterv1beta2.ClusterClassRef{Name: "test-cluster-class"},
		Version:   "v1.29.0",
		Variables: []clusterv1beta2.ClusterVariable{*variable},
	}

	cluster := builder.Cluster(namespace, name).
		WithLabels(map[string]string{
			clusterv1beta2.ProviderNameLabel: provider,
		}).
		WithTopology(topology).
		Build()

	// Set ControlPlaneEndpoint after building since ClusterBuilder doesn't support it
	cluster.Spec.ControlPlaneEndpoint = clusterv1beta2.APIEndpoint{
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
) *clusterv1beta2.Cluster {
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

	topology := &clusterv1beta2.Topology{
		ClassRef:  clusterv1beta2.ClusterClassRef{Name: "test-cluster-class"},
		Version:   "v1.29.0",
		Variables: []clusterv1beta2.ClusterVariable{*variable},
	}

	cluster := builder.Cluster(namespace, name).
		WithTopology(topology).
		Build()

	cluster.Spec.ControlPlaneEndpoint = clusterv1beta2.APIEndpoint{
		Host: host,
		Port: port,
	}

	return cluster
}

func Test_skipCiliumPreflight(t *testing.T) {
	tests := []struct {
		name    string
		cluster *clusterv1beta2.Cluster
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

func testCiliumValuesTemplate(t *testing.T) string {
	t.Helper()
	// We use the actual template from the chart so we can test the template values.
	template, err := os.ReadFile(
		"../../../../../charts/cluster-api-runtime-extensions-nutanix/addons/cni/cilium/values-template.yaml",
	)
	require.NoError(t, err)
	return string(template)
}

func testCiliumPreflightValuesTemplate(t *testing.T) string {
	t.Helper()
	// We use the actual template from the chart so we can test the template values.
	template, err := os.ReadFile(
		"../../../../../charts/cluster-api-runtime-extensions-nutanix/addons/cni/cilium/preflight-values-template.yaml",
	)
	require.NoError(t, err)
	return string(template)
}
