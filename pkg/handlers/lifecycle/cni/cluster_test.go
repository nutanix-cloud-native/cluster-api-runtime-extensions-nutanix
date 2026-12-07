// Copyright 2023 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cni

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
)

func Test_PodCIDR(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		cluster  *clusterv1.Cluster
		wantCIDR string
		wantErr  error
	}{
		{
			name: "no Pods CIDR set",
			cluster: &clusterv1.Cluster{
				Spec: clusterv1.ClusterSpec{},
			},
		},
		{
			name: "no Pods CIDR set, but Services CIDR is set",
			cluster: &clusterv1.Cluster{
				Spec: clusterv1.ClusterSpec{
					ClusterNetwork: clusterv1.ClusterNetwork{
						Services: clusterv1.NetworkRanges{
							CIDRBlocks: []string{"192.168.0.1/16"},
						},
					},
				},
			},
		},
		{
			name: "Pods CIDR set",
			cluster: &clusterv1.Cluster{
				Spec: clusterv1.ClusterSpec{
					ClusterNetwork: clusterv1.ClusterNetwork{
						Pods: clusterv1.NetworkRanges{
							CIDRBlocks: []string{"192.168.0.1/16"},
						},
					},
				},
			},
			wantCIDR: "192.168.0.1/16",
		},
		{
			name: "error: multiple Pods CIDRs set",
			cluster: &clusterv1.Cluster{
				Spec: clusterv1.ClusterSpec{
					ClusterNetwork: clusterv1.ClusterNetwork{
						Pods: clusterv1.NetworkRanges{
							CIDRBlocks: []string{"192.168.0.1/16", "10.0.0.1/16"},
						},
					},
				},
			},
			wantErr: ErrMultiplePodsCIDRBlocks,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cidr, err := PodCIDR(tt.cluster)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantCIDR, cidr)
		})
	}
}

func TestSupportsBrownfieldImplicitMultus(t *testing.T) {
	t.Parallel()

	clusterForProvider := func(provider string) *clusterv1.Cluster {
		return &clusterv1.Cluster{
			ObjectMeta: metav1.ObjectMeta{
				Labels: map[string]string{
					clusterv1.ProviderNameLabel: provider,
				},
			},
		}
	}

	assert.True(t, SupportsBrownfieldImplicitMultus(clusterForProvider("nutanix")))
	assert.True(t, SupportsBrownfieldImplicitMultus(clusterForProvider("eks")))
	assert.False(t, SupportsBrownfieldImplicitMultus(clusterForProvider("aws")))
	assert.False(t, SupportsBrownfieldImplicitMultus(clusterForProvider("docker")))
	assert.False(t, SupportsBrownfieldImplicitMultus(&clusterv1.Cluster{}))
	assert.False(t, SupportsBrownfieldImplicitMultus(nil))
}

func TestMultusHelmChartProxyKey(t *testing.T) {
	t.Parallel()

	key, ok := MultusHelmChartProxyKey(nil)
	assert.False(t, ok)
	assert.Empty(t, key)

	key, ok = MultusHelmChartProxyKey(&clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-cluster",
			Namespace: "test-ns",
		},
	})
	assert.False(t, ok)
	assert.Empty(t, key)

	key, ok = MultusHelmChartProxyKey(&clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-cluster",
			Namespace: "test-ns",
			Annotations: map[string]string{
				v1alpha1.ClusterUUIDAnnotationKey: "cluster-uuid-123",
			},
		},
	})
	assert.True(t, ok)
	assert.Equal(t, ctrlclient.ObjectKey{Namespace: "test-ns", Name: "multus-cluster-uuid-123"}, key)
}

func TestHasActiveMultusHelmChartProxy_And_IsMultusActive(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	utilruntime.Must(clusterv1.AddToScheme(scheme))
	utilruntime.Must(caaphv1.AddToScheme(scheme))

	newCluster := func(provider string) *clusterv1.Cluster {
		return &clusterv1.Cluster{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-cluster",
				Namespace: "test-ns",
				Labels: map[string]string{
					clusterv1.ProviderNameLabel: provider,
				},
				Annotations: map[string]string{
					v1alpha1.ClusterUUIDAnnotationKey: "uuid-1",
				},
			},
		}
	}

	t.Run("not found returns inactive", func(t *testing.T) {
		t.Parallel()
		cl := fake.NewClientBuilder().WithScheme(scheme).Build()
		key, active, err := HasActiveMultusHelmChartProxy(t.Context(), cl, newCluster("nutanix"))
		require.NoError(t, err)
		assert.False(t, active)
		assert.Equal(t, ctrlclient.ObjectKey{Namespace: "test-ns", Name: "multus-uuid-1"}, key)

		multusActive, err := IsMultusActive(
			t.Context(),
			cl,
			newCluster("nutanix"),
			&v1alpha1.CNI{Provider: v1alpha1.CNIProviderCilium},
		)
		require.NoError(t, err)
		assert.False(t, multusActive)
	})

	t.Run("active HelmChartProxy activates brownfield on nutanix and eks only", func(t *testing.T) {
		t.Parallel()
		hcp := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "multus-uuid-1",
				Namespace: "test-ns",
			},
		}
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(hcp).Build()

		_, active, err := HasActiveMultusHelmChartProxy(t.Context(), cl, newCluster("nutanix"))
		require.NoError(t, err)
		assert.True(t, active)

		for _, provider := range []string{"nutanix", "eks"} {
			multusActive, err := IsMultusActive(
				t.Context(),
				cl,
				newCluster(provider),
				&v1alpha1.CNI{Provider: v1alpha1.CNIProviderCilium},
			)
			require.NoError(t, err)
			assert.True(t, multusActive, "expected brownfield Multus active for %s", provider)
		}

		for _, provider := range []string{"aws", "docker"} {
			multusActive, err := IsMultusActive(
				t.Context(),
				cl,
				newCluster(provider),
				&v1alpha1.CNI{Provider: v1alpha1.CNIProviderCilium},
			)
			require.NoError(t, err)
			assert.False(t, multusActive, "expected brownfield Multus inactive for %s", provider)
		}
	})

	t.Run("deleting HelmChartProxy is treated as inactive", func(t *testing.T) {
		t.Parallel()
		now := metav1.Now()
		hcp := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "multus-uuid-1",
				Namespace:         "test-ns",
				DeletionTimestamp: &now,
				Finalizers:        []string{"helmchartproxy.addons.cluster.x-k8s.io"},
			},
		}
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(hcp).Build()

		_, active, err := HasActiveMultusHelmChartProxy(t.Context(), cl, newCluster("nutanix"))
		require.NoError(t, err)
		assert.False(t, active)
	})

	t.Run("explicit Multus config is active on any provider without reader lookup", func(t *testing.T) {
		t.Parallel()
		cl := fake.NewClientBuilder().WithScheme(scheme).Build()

		multusActive, err := IsMultusActive(
			t.Context(),
			cl,
			newCluster("docker"),
			&v1alpha1.CNI{
				Provider:   v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{Multus: &v1alpha1.Multus{}},
			},
		)
		require.NoError(t, err)
		assert.True(t, multusActive)

		multusActive, err = IsMultusActive(t.Context(), cl, newCluster("nutanix"), nil)
		require.NoError(t, err)
		assert.False(t, multusActive)
	})

	t.Run("reader error is propagated", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("apiserver unavailable")
		cl := fake.NewClientBuilder().
			WithScheme(scheme).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(
					context.Context,
					ctrlclient.WithWatch,
					ctrlclient.ObjectKey,
					ctrlclient.Object,
					...ctrlclient.GetOption,
				) error {
					return boom
				},
			}).
			Build()

		_, active, err := HasActiveMultusHelmChartProxy(t.Context(), cl, newCluster("nutanix"))
		require.ErrorIs(t, err, boom)
		assert.False(t, active)
	})
}
