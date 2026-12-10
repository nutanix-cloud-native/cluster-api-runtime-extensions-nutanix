//go:build e2e

// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/onsi/gomega"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	capie2e "sigs.k8s.io/cluster-api/test/e2e"
	capiframework "sigs.k8s.io/cluster-api/test/framework"
	"sigs.k8s.io/cluster-api/test/framework/clusterctl"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/test/e2e/framework"
)

type stubClusterProxy struct {
	capiframework.ClusterProxy
	name               string
	kubeconfigPath     string
	k8sClient          client.Client
	workloadProxy      capiframework.ClusterProxy
	logsCollectedCount int
	workloadLookups    int
	panicOnCollectLogs bool
}

func (p *stubClusterProxy) GetName() string {
	return p.name
}

func (p *stubClusterProxy) GetKubeconfigPath() string {
	return p.kubeconfigPath
}

func (p *stubClusterProxy) GetClient() client.Client {
	return p.k8sClient
}

func (p *stubClusterProxy) GetWorkloadCluster(
	ctx context.Context,
	namespace, name string,
	_ ...capiframework.Option,
) capiframework.ClusterProxy {
	p.workloadLookups++
	secretKey := client.ObjectKey{Namespace: namespace, Name: name + "-kubeconfig"}
	if err := p.k8sClient.Get(ctx, secretKey, &corev1.Secret{}); err != nil {
		panic("GetWorkloadCluster called without kubeconfig secret: " + err.Error())
	}
	if p.workloadProxy == nil {
		panic("GetWorkloadCluster called without configured workloadProxy")
	}
	return p.workloadProxy
}

func (p *stubClusterProxy) CollectWorkloadClusterLogs(_ context.Context, _, _, _ string) {
	if p.panicOnCollectLogs {
		panic("simulated GINKGO_PANIC during log collection")
	}
	p.logsCollectedCount++
}

func newStubClusterProxy(t *testing.T, initObjs ...client.Object) *stubClusterProxy {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, apiextensionsv1.AddToScheme(scheme))
	require.NoError(t, clusterv1.AddToScheme(scheme))

	return &stubClusterProxy{
		name:           "bootstrap",
		kubeconfigPath: filepath.Join(t.TempDir(), "kubeconfig"),
		k8sClient:      fake.NewClientBuilder().WithScheme(scheme).WithObjects(initObjs...).Build(),
	}
}

func TestCleanupQuickStartSpec_BeforeEachFailedBeforeSetup(t *testing.T) {
	gomega.RegisterTestingT(t)

	require.NotPanics(t, func() {
		framework.CleanupQuickStartSpec(t.Context(), "quick-start", nil)
	})

	var watchCanceled bool
	state := &framework.QuickStartSpecState{
		CancelWatches: func() { watchCanceled = true },
	}
	require.NotPanics(t, func() {
		framework.CleanupQuickStartSpec(t.Context(), "quick-start", state)
	})
	assert.True(t, watchCanceled, "cancelWatches should still run when non-nil")
	assert.Empty(t, *state)
}

func TestCleanupQuickStartSpec_NamespaceCreatedBeforeClusterInitialized(t *testing.T) {
	gomega.RegisterTestingT(t)

	for _, tc := range []struct {
		name             string
		clusterResources *clusterctl.ApplyClusterTemplateAndWaitResult
	}{
		{
			name:             "nil clusterResources",
			clusterResources: nil,
		},
		{
			name:             "empty clusterResources with nil Cluster",
			clusterResources: &clusterctl.ApplyClusterTemplateAndWaitResult{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gomega.RegisterTestingT(t)

			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "quick-start-abc123"}}
			ccNs := &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: "quick-start-abc123-clusterclass"},
			}
			proxy := newStubClusterProxy(t, ns, ccNs)
			var watchCanceled bool

			state := &framework.QuickStartSpecState{
				Input: capie2e.QuickStartSpecInput{
					E2EConfig: &clusterctl.E2EConfig{
						Intervals: map[string][]string{
							"default/wait-delete-cluster": {"1s", "100ms"},
						},
					},
					ClusterctlConfigPath:                  filepath.Join(t.TempDir(), "clusterctl.yaml"),
					BootstrapClusterProxy:                 proxy,
					ArtifactFolder:                        t.TempDir(),
					DeployClusterClassInSeparateNamespace: true,
				},
				Namespace:             ns,
				ClusterClassNamespace: ccNs,
				CancelWatches:         func() { watchCanceled = true },
				ClusterResources:      tc.clusterResources,
			}

			require.NotPanics(t, func() {
				framework.CleanupQuickStartSpec(t.Context(), "quick-start", state)
			})

			assert.True(t, watchCanceled)
			assert.Equal(
				t,
				0,
				proxy.logsCollectedCount,
				"workload cluster logs must not be collected when cluster was never created",
			)
			assert.Empty(t, *state)

			err := proxy.GetClient().Get(
				t.Context(),
				client.ObjectKeyFromObject(ns),
				&corev1.Namespace{},
			)
			assert.True(t, apierrors.IsNotFound(err), "spec namespace should be deleted")

			err = proxy.GetClient().Get(
				t.Context(),
				client.ObjectKeyFromObject(ccNs),
				&corev1.Namespace{},
			)
			assert.True(t, apierrors.IsNotFound(err), "clusterclass namespace should be deleted")
		})
	}
}

func TestCleanupQuickStartSpec_SkipCleanupPreservesNamespaces(t *testing.T) {
	gomega.RegisterTestingT(t)

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "quick-start-keep"}}
	ccNs := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "quick-start-keep-clusterclass"}}
	proxy := newStubClusterProxy(t, ns, ccNs)
	var watchCanceled bool

	state := &framework.QuickStartSpecState{
		Input: capie2e.QuickStartSpecInput{
			E2EConfig:                             &clusterctl.E2EConfig{},
			ClusterctlConfigPath:                  filepath.Join(t.TempDir(), "clusterctl.yaml"),
			BootstrapClusterProxy:                 proxy,
			ArtifactFolder:                        t.TempDir(),
			SkipCleanup:                           true,
			DeployClusterClassInSeparateNamespace: true,
		},
		Namespace:             ns,
		ClusterClassNamespace: ccNs,
		CancelWatches:         func() { watchCanceled = true },
		ClusterResources:      &clusterctl.ApplyClusterTemplateAndWaitResult{},
	}

	require.NotPanics(t, func() {
		framework.CleanupQuickStartSpec(t.Context(), "quick-start", state)
	})

	assert.True(t, watchCanceled)
	assert.Empty(t, *state)
	require.NoError(
		t,
		proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ns), &corev1.Namespace{}),
	)
	require.NoError(
		t,
		proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ccNs), &corev1.Namespace{}),
	)
}

func TestCleanupSelfHostedSpec_BeforeEachFailedOrSkippedBeforeSetup(t *testing.T) {
	gomega.RegisterTestingT(t)

	require.NotPanics(t, func() {
		framework.CleanupSelfHostedSpec(t.Context(), "self-hosted", nil)
	})

	var order []string
	state := &framework.SelfHostedSpecState{
		CancelWatches:           func() { order = append(order, "bootstrap") },
		SelfHostedCancelWatches: func() { order = append(order, "self-hosted") },
	}
	require.NotPanics(t, func() {
		framework.CleanupSelfHostedSpec(t.Context(), "self-hosted", state)
	})
	assert.Equal(t, []string{"self-hosted", "bootstrap"}, order)
	assert.Empty(t, *state)
}

func TestCleanupSelfHostedSpec_NamespaceCreatedBeforeClusterInitialized(t *testing.T) {
	gomega.RegisterTestingT(t)

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "self-hosted-abc123"}}
	proxy := newStubClusterProxy(t, ns)
	var watchCanceled bool

	state := &framework.SelfHostedSpecState{
		Input: framework.SelfHostedSpecInput{
			E2EConfig: &clusterctl.E2EConfig{
				Intervals: map[string][]string{
					"default/wait-delete-cluster": {"1s", "100ms"},
				},
			},
			ClusterctlConfigPath:  filepath.Join(t.TempDir(), "clusterctl.yaml"),
			BootstrapClusterProxy: proxy,
			ArtifactFolder:        t.TempDir(),
		},
		Namespace:     ns,
		CancelWatches: func() { watchCanceled = true },
	}

	require.NotPanics(t, func() {
		framework.CleanupSelfHostedSpec(t.Context(), "self-hosted", state)
	})

	assert.True(t, watchCanceled)
	assert.Equal(t, 0, proxy.logsCollectedCount)
	assert.Empty(t, *state)
	err := proxy.GetClient().Get(
		t.Context(),
		client.ObjectKeyFromObject(ns),
		&corev1.Namespace{},
	)
	assert.True(t, apierrors.IsNotFound(err), "spec namespace should be deleted")
}

func TestCleanupQuickStartSpec_PopulatedClusterCollectsLogsDumpsWorkloadAndCleansUp(t *testing.T) {
	gomega.RegisterTestingT(t)

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "quick-start-populated"}}
	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "workload-1",
			Namespace: ns.Name,
		},
	}
	kubeconfigSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "workload-1-kubeconfig",
			Namespace: ns.Name,
		},
	}
	proxy := newStubClusterProxy(t, ns, cluster, kubeconfigSecret)
	proxy.workloadProxy = newStubClusterProxy(
		t,
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-0"}},
	)
	artifactDir := t.TempDir()
	var watchCanceled bool

	state := &framework.QuickStartSpecState{
		Input: capie2e.QuickStartSpecInput{
			E2EConfig: &clusterctl.E2EConfig{
				Intervals: map[string][]string{
					"default/wait-delete-cluster": {"1s", "100ms"},
				},
			},
			ClusterctlConfigPath:  filepath.Join(t.TempDir(), "clusterctl.yaml"),
			BootstrapClusterProxy: proxy,
			ArtifactFolder:        artifactDir,
		},
		Namespace:        ns,
		CancelWatches:    func() { watchCanceled = true },
		ClusterResources: &clusterctl.ApplyClusterTemplateAndWaitResult{Cluster: cluster},
	}

	require.NotPanics(t, func() {
		framework.CleanupQuickStartSpec(t.Context(), "quick-start", state)
	})

	assert.True(t, watchCanceled)
	assert.Equal(t, 1, proxy.logsCollectedCount, "workload cluster logs should be collected when cluster is set")
	assert.Equal(t, 1, proxy.workloadLookups, "workload cluster resources should be dumped when kubeconfig exists")
	assert.FileExists(
		t,
		filepath.Join(artifactDir, "clusters", "workload-1", "resources", "Node", "worker-0.yaml"),
	)
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(cluster), &clusterv1.Cluster{}),
		),
		"cluster should be deleted",
	)
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ns), &corev1.Namespace{}),
		),
		"spec namespace should be deleted",
	)
}

func TestCleanupQuickStartSpec_ClusterExistsWithoutKubeconfigStillCleansUp(t *testing.T) {
	gomega.RegisterTestingT(t)

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "quick-start-no-kubeconfig"}}
	ccNs := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "quick-start-no-kubeconfig-clusterclass"},
	}
	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "workload-no-kubeconfig",
			Namespace: ns.Name,
		},
	}
	proxy := newStubClusterProxy(t, ns, ccNs, cluster)
	var watchCanceled bool

	state := &framework.QuickStartSpecState{
		Input: capie2e.QuickStartSpecInput{
			E2EConfig: &clusterctl.E2EConfig{
				Intervals: map[string][]string{
					"default/wait-delete-cluster": {"1s", "100ms"},
				},
			},
			ClusterctlConfigPath:                  filepath.Join(t.TempDir(), "clusterctl.yaml"),
			BootstrapClusterProxy:                 proxy,
			ArtifactFolder:                        t.TempDir(),
			DeployClusterClassInSeparateNamespace: true,
		},
		Namespace:             ns,
		ClusterClassNamespace: ccNs,
		CancelWatches:         func() { watchCanceled = true },
		ClusterResources:      &clusterctl.ApplyClusterTemplateAndWaitResult{Cluster: cluster},
	}

	require.NotPanics(t, func() {
		framework.CleanupQuickStartSpec(t.Context(), "quick-start", state)
	})

	assert.True(t, watchCanceled)
	assert.Equal(t, 0, proxy.workloadLookups, "GetWorkloadCluster must not be called without kubeconfig secret")
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(cluster), &clusterv1.Cluster{}),
		),
		"cluster should be deleted",
	)
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ns), &corev1.Namespace{}),
		),
		"spec namespace should be deleted",
	)
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ccNs), &corev1.Namespace{}),
		),
		"clusterclass namespace should be deleted",
	)
}

func TestCleanupQuickStartSpec_DumpFailureStillDeletesClusterNamespacesAndResetsRetryState(t *testing.T) {
	gomega.RegisterTestingT(t)

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "quick-start-dump-fail"}}
	ccNs := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "quick-start-dump-fail-clusterclass"},
	}
	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "workload-dump-fail",
			Namespace: ns.Name,
		},
	}
	proxy := newStubClusterProxy(t, ns, ccNs, cluster)
	proxy.panicOnCollectLogs = true
	var watchCancelCount int

	state := &framework.QuickStartSpecState{
		Input: capie2e.QuickStartSpecInput{
			E2EConfig: &clusterctl.E2EConfig{
				Intervals: map[string][]string{
					"default/wait-delete-cluster": {"1s", "100ms"},
				},
			},
			ClusterctlConfigPath:                  filepath.Join(t.TempDir(), "clusterctl.yaml"),
			BootstrapClusterProxy:                 proxy,
			ArtifactFolder:                        t.TempDir(),
			DeployClusterClassInSeparateNamespace: true,
		},
		Namespace:             ns,
		ClusterClassNamespace: ccNs,
		CancelWatches:         func() { watchCancelCount++ },
		ClusterResources:      &clusterctl.ApplyClusterTemplateAndWaitResult{Cluster: cluster},
	}

	require.PanicsWithValue(t, "simulated GINKGO_PANIC during log collection", func() {
		framework.CleanupQuickStartSpec(t.Context(), "quick-start", state)
	})

	assert.Equal(t, 1, watchCancelCount)
	assert.Empty(t, *state, "state must be zeroed even when cleanup panics")
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(cluster), &clusterv1.Cluster{}),
		),
		"cluster should still be deleted when dump panics",
	)
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ns), &corev1.Namespace{}),
		),
		"spec namespace should still be deleted when dump panics",
	)
	assert.True(
		t,
		apierrors.IsNotFound(
			proxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ccNs), &corev1.Namespace{}),
		),
		"clusterclass namespace should still be deleted when dump panics",
	)

	// Simulate a second --flake-attempts retry that fails in an outer BeforeEach before
	// QuickStartSpec's inner BeforeEach runs: state from attempt 1 must not be re-used.
	require.NotPanics(t, func() {
		framework.CleanupQuickStartSpec(t.Context(), "quick-start", state)
	})
	assert.Equal(t, 1, watchCancelCount)
}

func TestCleanupSelfHostedSpec_SelfHostedDumpFailureStillCleansUpBootstrapAndResetsRetryState(t *testing.T) {
	gomega.RegisterTestingT(t)

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "self-hosted-dump-fail"}}
	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "workload-self-hosted",
			Namespace: ns.Name,
		},
	}
	bootstrapProxy := newStubClusterProxy(t, ns, cluster)
	selfHostedProxy := newStubClusterProxy(t, ns)
	selfHostedProxy.panicOnCollectLogs = true

	var (
		bootstrapWatchCancelCount  int
		selfHostedWatchCancelCount int
	)

	state := &framework.SelfHostedSpecState{
		Input: framework.SelfHostedSpecInput{
			E2EConfig: &clusterctl.E2EConfig{
				Intervals: map[string][]string{
					"default/wait-delete-cluster": {"1s", "100ms"},
				},
			},
			ClusterctlConfigPath:  filepath.Join(t.TempDir(), "clusterctl.yaml"),
			BootstrapClusterProxy: bootstrapProxy,
			ArtifactFolder:        t.TempDir(),
		},
		Namespace:               ns,
		CancelWatches:           func() { bootstrapWatchCancelCount++ },
		ClusterResources:        &clusterctl.ApplyClusterTemplateAndWaitResult{Cluster: cluster},
		SelfHostedClusterProxy:  selfHostedProxy,
		SelfHostedNamespace:     ns,
		SelfHostedCancelWatches: func() { selfHostedWatchCancelCount++ },
		SelfHostedCluster:       cluster,
	}

	require.PanicsWithValue(t, "simulated GINKGO_PANIC during log collection", func() {
		framework.CleanupSelfHostedSpec(t.Context(), "self-hosted", state)
	})

	assert.Equal(t, 1, bootstrapWatchCancelCount, "bootstrap watch must be canceled even when self-hosted dump fails")
	assert.Equal(t, 1, selfHostedWatchCancelCount, "self-hosted watch must be canceled")
	assert.Empty(t, *state, "state must be zeroed even when self-hosted cleanup panics")
	assert.True(
		t,
		apierrors.IsNotFound(
			bootstrapProxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(cluster), &clusterv1.Cluster{}),
		),
		"bootstrap cluster should still be deleted when self-hosted dump panics",
	)
	assert.True(
		t,
		apierrors.IsNotFound(
			bootstrapProxy.GetClient().Get(t.Context(), client.ObjectKeyFromObject(ns), &corev1.Namespace{}),
		),
		"bootstrap spec namespace should still be deleted when self-hosted dump panics",
	)

	// Simulate a second --flake-attempts retry that fails before SelfHostedSpec's BeforeEach runs:
	// SelfHostedCluster/SelfHostedNamespace from attempt 1 must not leak into attempt 2.
	require.NotPanics(t, func() {
		framework.CleanupSelfHostedSpec(t.Context(), "self-hosted", state)
	})
	assert.Equal(t, 1, bootstrapWatchCancelCount)
	assert.Equal(t, 1, selfHostedWatchCancelCount)
	assert.Equal(t, 1, bootstrapProxy.logsCollectedCount)
}
