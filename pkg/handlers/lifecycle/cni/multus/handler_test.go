// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package multus

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/config"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
)

const (
	testDefaultsNamespace = "caren-system"
	testClusterNamespace  = "workload-ns"
	testClusterUUID       = "11111111-2222-3333-4444-555555555555"
)

func newMultusTestScheme(t *testing.T) *k8sruntime.Scheme {
	t.Helper()
	scheme := k8sruntime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(clusterv1.AddToScheme(scheme))
	utilruntime.Must(caaphv1.AddToScheme(scheme))
	return scheme
}

func loadDefaultMultusValuesTemplate(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	p := filepath.Join(
		filepath.Dir(thisFile),
		"..", "..", "..", "..", "..",
		"charts", "cluster-api-runtime-extensions-nutanix",
		"addons", "cni", "multus", "values-template.yaml",
	)
	raw, err := os.ReadFile(p)
	require.NoError(t, err)
	return string(raw)
}

func newDefaultSystemConfigMaps(t *testing.T) []ctrlclient.Object {
	t.Helper()
	return []ctrlclient.Object{
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "default-helm-addons-config",
				Namespace: testDefaultsNamespace,
			},
			Data: map[string]string{
				string(config.Multus): "ChartName: multus\nChartVersion: 0.1.1\nRepositoryURL: https://nutanix.github.io/helm-releases\n",
			},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "default-multus-values-template",
				Namespace: testDefaultsNamespace,
			},
			Data: map[string]string{
				"values.yaml": loadDefaultMultusValuesTemplate(t),
			},
		},
	}
}

func newFakeClientMarkingHelmChartProxyReady(
	t *testing.T,
	objs ...ctrlclient.Object,
) ctrlclient.Client {
	t.Helper()
	scheme := newMultusTestScheme(t)
	return fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&caaphv1.HelmChartProxy{}).
		WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			Patch: func(
				ctx context.Context,
				cl ctrlclient.WithWatch,
				obj ctrlclient.Object,
				patch ctrlclient.Patch,
				opts ...ctrlclient.PatchOption,
			) error {
				if err := cl.Patch(ctx, obj, patch, opts...); err != nil {
					return err
				}
				hcp, ok := obj.(*caaphv1.HelmChartProxy)
				if !ok {
					return nil
				}
				stored := &caaphv1.HelmChartProxy{}
				if err := cl.Get(ctx, ctrlclient.ObjectKeyFromObject(hcp), stored); err != nil {
					return err
				}
				stored.Status.ObservedGeneration = stored.Generation
				apimeta.SetStatusCondition(&stored.Status.Conditions, metav1.Condition{
					Type:               clusterv1.ReadyCondition,
					Status:             metav1.ConditionTrue,
					Reason:             "Ready",
					LastTransitionTime: metav1.Now(),
				})
				return cl.Status().Update(ctx, stored)
			},
		}).
		Build()
}

func newMultusHandlerWithDefaultsNamespace(t *testing.T, cl ctrlclient.Client) *MultusHandler {
	t.Helper()
	globalOpts := options.NewGlobalOptions()
	flagSet := pflag.NewFlagSet("test", pflag.ContinueOnError)
	globalOpts.AddFlags(flagSet)
	require.NoError(t, flagSet.Parse([]string{"--defaults-namespace=" + testDefaultsNamespace}))

	cfg := NewMultusConfig(globalOpts)
	getter := config.NewHelmChartGetterFromConfigMap(
		globalOpts.HelmAddonsConfigMapName(),
		globalOpts.DefaultsNamespace(),
		cl,
	)
	return New(cl, cfg, getter)
}

func newTestCluster(t *testing.T, provider string, cniCfg *v1alpha1.CNI) *clusterv1.Cluster {
	t.Helper()
	var vars []clusterv1.ClusterVariable
	if cniCfg != nil {
		spec := apivariables.ClusterConfigSpec{
			Addons: &apivariables.Addons{
				CNI: cniCfg,
			},
		}
		raw, err := json.Marshal(spec)
		require.NoError(t, err)
		vars = []clusterv1.ClusterVariable{{
			Name: v1alpha1.ClusterConfigVariableName,
			Value: apiextensionsv1.JSON{
				Raw: raw,
			},
		}}
	}

	return &clusterv1.Cluster{
		TypeMeta: metav1.TypeMeta{
			APIVersion: clusterv1.GroupVersion.String(),
			Kind:       "Cluster",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "workload-1",
			Namespace: testClusterNamespace,
			UID:       "cluster-uid-1",
			Labels: map[string]string{
				clusterv1.ProviderNameLabel: provider,
			},
			Annotations: map[string]string{
				v1alpha1.ClusterUUIDAnnotationKey: testClusterUUID,
			},
		},
		Spec: clusterv1.ClusterSpec{
			Topology: clusterv1.Topology{
				ClassRef:  clusterv1.ClusterClassRef{Name: "quick-start"},
				Version:   "v1.35.0",
				Variables: vars,
			},
		},
	}
}

func TestMultusHandler_GreenfieldOptOutSkipsAllProviders(t *testing.T) {
	t.Parallel()

	for _, provider := range []string{"aws", "docker", "eks", "nutanix"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			cluster := newTestCluster(t, provider, &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
				},
			})
			objs := append(newDefaultSystemConfigMaps(t), cluster)
			cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
			h := newMultusHandlerWithDefaultsNamespace(t, cl)

			resp := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
			h.AfterControlPlaneInitialized(t.Context(), &runtimehooksv1.AfterControlPlaneInitializedRequest{
				Cluster: *cluster,
			}, resp)

			assert.NotEqual(t, runtimehooksv1.ResponseStatusFailure, resp.Status)

			hcp := &caaphv1.HelmChartProxy{}
			err := cl.Get(t.Context(), ctrlclient.ObjectKey{
				Namespace: testClusterNamespace,
				Name:      "multus-" + testClusterUUID,
			}, hcp)
			assert.True(
				t,
				apierrors.IsNotFound(err),
				"expected no multus HelmChartProxy for greenfield %s cluster",
				provider,
			)
		})
	}
}

func TestMultusHandler_GreenfieldOptInDeploysAcrossAllProvidersAndCNIs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		provider   string
		cniName    string
		wantSocket string
	}{
		{provider: "aws", cniName: v1alpha1.CNIProviderCilium, wantSocket: "/run/cilium/cilium.sock"},
		{provider: "docker", cniName: v1alpha1.CNIProviderCilium, wantSocket: "/run/cilium/cilium.sock"},
		{provider: "eks", cniName: v1alpha1.CNIProviderCalico, wantSocket: "/var/run/calico/cni-server.sock"},
		{
			provider:   "nutanix",
			cniName:    v1alpha1.CNIProviderFlow,
			wantSocket: "/var/run/ovn-kubernetes/cni/ovn-cni-server.sock",
		},
	}

	for _, tc := range cases {
		t.Run(tc.provider+"-"+tc.cniName, func(t *testing.T) {
			t.Parallel()
			cluster := newTestCluster(t, tc.provider, &v1alpha1.CNI{
				Provider: tc.cniName,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					Multus:   &v1alpha1.Multus{},
				},
			})
			objs := append(newDefaultSystemConfigMaps(t), cluster)
			cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
			h := newMultusHandlerWithDefaultsNamespace(t, cl)

			resp := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
			h.AfterControlPlaneInitialized(t.Context(), &runtimehooksv1.AfterControlPlaneInitializedRequest{
				Cluster: *cluster,
			}, resp)
			require.Equal(t, runtimehooksv1.ResponseStatusSuccess, resp.Status, resp.Message)

			hcp := &caaphv1.HelmChartProxy{}
			require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKey{
				Namespace: testClusterNamespace,
				Name:      "multus-" + testClusterUUID,
			}, hcp))
			assert.Equal(t, "multus", hcp.Spec.ChartName)
			assert.Equal(t, "0.1.1", hcp.Spec.Version)
			assert.Equal(t, metav1.NamespaceSystem, hcp.Spec.ReleaseNamespace)
			assert.Equal(t, "multus", hcp.Spec.ReleaseName)
			assert.Contains(t, hcp.Spec.ValuesTemplate, tc.wantSocket)
			assert.Contains(t, hcp.Spec.ValuesTemplate, "memory: null")
			assert.NotContains(t, hcp.Spec.ValuesTemplate, "cni-readiness-sock")
		})
	}
}

func TestMultusHandler_BrownfieldSupport(t *testing.T) {
	t.Parallel()

	for _, provider := range []string{"nutanix", "eks"} {
		t.Run("reconciles existing active HelmChartProxy on "+provider+" without mutating Cluster", func(t *testing.T) {
			t.Parallel()
			cluster := newTestCluster(t, provider, &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
				},
			})
			existingHCP := &caaphv1.HelmChartProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "multus-" + testClusterUUID,
					Namespace: testClusterNamespace,
				},
				Spec: caaphv1.HelmChartProxySpec{
					ChartName:        "multus",
					Version:          "0.1.0",
					ReleaseNamespace: metav1.NamespaceSystem,
					ReleaseName:      "multus",
					ValuesTemplate:   "stale: true\n",
				},
			}
			objs := append(newDefaultSystemConfigMaps(t), cluster.DeepCopy(), existingHCP)
			cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
			h := newMultusHandlerWithDefaultsNamespace(t, cl)

			resp := &runtimehooksv1.BeforeClusterUpgradeResponse{}
			h.BeforeClusterUpgrade(t.Context(), &runtimehooksv1.BeforeClusterUpgradeRequest{
				Cluster: *cluster,
			}, resp)
			require.Equal(t, runtimehooksv1.ResponseStatusSuccess, resp.Status, resp.Message)

			updatedHCP := &caaphv1.HelmChartProxy{}
			require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKeyFromObject(existingHCP), updatedHCP))
			assert.Equal(t, "0.1.1", updatedHCP.Spec.Version)
			assert.Contains(t, updatedHCP.Spec.ValuesTemplate, "/run/cilium/cilium.sock")

			storedCluster := &clusterv1.Cluster{}
			require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKeyFromObject(cluster), storedCluster))
			assert.Equal(t, cluster.Spec, storedCluster.Spec)
		})
	}

	t.Run("does not reconcile deleting HelmChartProxy on brownfield cluster", func(t *testing.T) {
		t.Parallel()
		cluster := newTestCluster(t, "nutanix", &v1alpha1.CNI{
			Provider: v1alpha1.CNIProviderCilium,
		})
		now := metav1.Now()
		deletingHCP := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "multus-" + testClusterUUID,
				Namespace:         testClusterNamespace,
				DeletionTimestamp: &now,
				Finalizers:        []string{"helmchartproxy.addons.cluster.x-k8s.io"},
			},
			Spec: caaphv1.HelmChartProxySpec{
				Version: "0.1.0",
			},
		}
		objs := append(newDefaultSystemConfigMaps(t), cluster, deletingHCP)
		cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
		h := newMultusHandlerWithDefaultsNamespace(t, cl)

		resp := &runtimehooksv1.BeforeClusterUpgradeResponse{}
		h.BeforeClusterUpgrade(t.Context(), &runtimehooksv1.BeforeClusterUpgradeRequest{
			Cluster: *cluster,
		}, resp)
		assert.NotEqual(t, runtimehooksv1.ResponseStatusFailure, resp.Status)

		got := &caaphv1.HelmChartProxy{}
		require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKeyFromObject(deletingHCP), got))
		assert.Equal(t, "0.1.0", got.Spec.Version)
	})

	t.Run("does not trigger brownfield reconciliation on aws or docker", func(t *testing.T) {
		t.Parallel()
		for _, provider := range []string{"aws", "docker"} {
			cluster := newTestCluster(t, provider, &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
			})
			staleHCP := &caaphv1.HelmChartProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "multus-" + testClusterUUID,
					Namespace: testClusterNamespace,
				},
				Spec: caaphv1.HelmChartProxySpec{
					Version: "0.1.0",
				},
			}
			objs := append(newDefaultSystemConfigMaps(t), cluster, staleHCP)
			cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
			h := newMultusHandlerWithDefaultsNamespace(t, cl)

			resp := &runtimehooksv1.BeforeClusterUpgradeResponse{}
			h.BeforeClusterUpgrade(t.Context(), &runtimehooksv1.BeforeClusterUpgradeRequest{
				Cluster: *cluster,
			}, resp)
			assert.NotEqual(t, runtimehooksv1.ResponseStatusFailure, resp.Status)

			got := &caaphv1.HelmChartProxy{}
			require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKeyFromObject(staleHCP), got))
			assert.Equal(t, "0.1.0", got.Spec.Version)
		}
	})

	t.Run("adopts brownfield HelmChartProxy in-place when cluster opts in with custom values", func(t *testing.T) {
		t.Parallel()
		customCM := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "adopted-multus-values",
				Namespace: testClusterNamespace,
			},
			Data: map[string]string{
				"values.yaml": "daemonConfig:\n  logLevel: error\n",
			},
		}
		cluster := newTestCluster(t, "nutanix", &v1alpha1.CNI{
			Provider: v1alpha1.CNIProviderCilium,
			GenericCNI: v1alpha1.GenericCNI{
				Strategy: v1alpha1.AddonStrategyHelmAddon,
				Multus: &v1alpha1.Multus{
					AddonConfig: v1alpha1.AddonConfig{
						Values: &v1alpha1.AddonValues{
							SourceRef: &v1alpha1.ValuesReference{
								Kind: "ConfigMap",
								Name: customCM.Name,
							},
						},
					},
				},
			},
		})
		existingHCP := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "multus-" + testClusterUUID,
				Namespace: testClusterNamespace,
			},
			Spec: caaphv1.HelmChartProxySpec{
				ChartName:        "multus",
				Version:          "0.1.0",
				ReleaseNamespace: metav1.NamespaceSystem,
				ReleaseName:      "multus",
				ValuesTemplate:   "stale: true\n",
			},
		}
		objs := append(newDefaultSystemConfigMaps(t), cluster, customCM, existingHCP)
		cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
		h := newMultusHandlerWithDefaultsNamespace(t, cl)

		resp := &runtimehooksv1.BeforeClusterUpgradeResponse{}
		h.BeforeClusterUpgrade(t.Context(), &runtimehooksv1.BeforeClusterUpgradeRequest{
			Cluster: *cluster,
		}, resp)
		require.Equal(t, runtimehooksv1.ResponseStatusSuccess, resp.Status, resp.Message)

		updatedHCP := &caaphv1.HelmChartProxy{}
		require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKeyFromObject(existingHCP), updatedHCP))
		assert.Equal(t, "0.1.1", updatedHCP.Spec.Version)
		assert.Contains(t, updatedHCP.Spec.ValuesTemplate, "logLevel: error")
		assert.Contains(t, updatedHCP.Spec.ValuesTemplate, "/run/cilium/cilium.sock")
		assert.Contains(t, updatedHCP.Spec.ValuesTemplate, "memory: null")
	})
}

func TestMultusHandler_CustomValuesConfigMapMergesOperationalDefaults(t *testing.T) {
	t.Parallel()

	t.Run(
		"injects readinessIndicatorFile and resources.limits.memory null when omitted and sets OwnerReference",
		func(t *testing.T) {
			t.Parallel()
			customCM := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "workload-1-multus-helm-values",
					Namespace: testClusterNamespace,
				},
				Data: map[string]string{
					"values.yaml": `nodeSelector:
  network-role: secondary
daemonConfig:
  logLevel: error
resources:
  limits:
    cpu: 200m
`,
				},
			}
			cluster := newTestCluster(t, "nutanix", &v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Strategy: v1alpha1.AddonStrategyHelmAddon,
					Multus: &v1alpha1.Multus{
						AddonConfig: v1alpha1.AddonConfig{
							Values: &v1alpha1.AddonValues{
								SourceRef: &v1alpha1.ValuesReference{
									Kind: "ConfigMap",
									Name: customCM.Name,
								},
							},
						},
					},
				},
			})
			objs := append(newDefaultSystemConfigMaps(t), cluster, customCM)
			cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
			h := newMultusHandlerWithDefaultsNamespace(t, cl)

			resp := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
			h.AfterControlPlaneInitialized(t.Context(), &runtimehooksv1.AfterControlPlaneInitializedRequest{
				Cluster: *cluster,
			}, resp)
			require.Equal(t, runtimehooksv1.ResponseStatusSuccess, resp.Status, resp.Message)

			updatedCM := &corev1.ConfigMap{}
			require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKeyFromObject(customCM), updatedCM))
			require.Len(t, updatedCM.OwnerReferences, 1)
			assert.Equal(t, cluster.Name, updatedCM.OwnerReferences[0].Name)
			assert.Equal(t, cluster.UID, updatedCM.OwnerReferences[0].UID)

			hcp := &caaphv1.HelmChartProxy{}
			require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKey{
				Namespace: testClusterNamespace,
				Name:      "multus-" + testClusterUUID,
			}, hcp))

			var rendered map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(hcp.Spec.ValuesTemplate), &rendered))

			nodeSelector, ok := rendered["nodeSelector"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "secondary", nodeSelector["network-role"])

			daemonCfg, ok := rendered["daemonConfig"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "error", daemonCfg["logLevel"])
			assert.Equal(t, "/run/cilium/cilium.sock", daemonCfg["readinessIndicatorFile"])

			resources, ok := rendered["resources"].(map[string]any)
			require.True(t, ok)
			limits, ok := resources["limits"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "200m", limits["cpu"])
			memVal, memPresent := limits["memory"]
			assert.True(t, memPresent, "expected resources.limits.memory key to be present as null")
			assert.Nil(t, memVal)
		},
	)

	t.Run("preserves explicit empty readinessIndicatorFile and explicit memory limit", func(t *testing.T) {
		t.Parallel()
		fn := templateValuesFunc(v1alpha1.CNI{Provider: v1alpha1.CNIProviderCilium}, true)
		out, err := fn(nil, `daemonConfig:
  readinessIndicatorFile: ""
resources:
  limits:
    memory: 512Mi
`)
		require.NoError(t, err)

		var rendered map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(out), &rendered))
		daemonCfg := rendered["daemonConfig"].(map[string]any)
		assert.Empty(t, daemonCfg["readinessIndicatorFile"])

		limits := rendered["resources"].(map[string]any)["limits"].(map[string]any)
		assert.Equal(t, "512Mi", limits["memory"])
	})

	t.Run("fails on missing custom ConfigMap or malformed sections", func(t *testing.T) {
		t.Parallel()
		cluster := newTestCluster(t, "docker", &v1alpha1.CNI{
			Provider: v1alpha1.CNIProviderCilium,
			GenericCNI: v1alpha1.GenericCNI{
				Strategy: v1alpha1.AddonStrategyHelmAddon,
				Multus: &v1alpha1.Multus{
					AddonConfig: v1alpha1.AddonConfig{
						Values: &v1alpha1.AddonValues{
							SourceRef: &v1alpha1.ValuesReference{
								Kind: "ConfigMap",
								Name: "missing-multus-cm",
							},
						},
					},
				},
			},
		})
		objs := append(newDefaultSystemConfigMaps(t), cluster)
		cl := newFakeClientMarkingHelmChartProxyReady(t, objs...)
		h := newMultusHandlerWithDefaultsNamespace(t, cl)

		resp := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
		h.AfterControlPlaneInitialized(t.Context(), &runtimehooksv1.AfterControlPlaneInitializedRequest{
			Cluster: *cluster,
		}, resp)
		assert.Equal(t, runtimehooksv1.ResponseStatusFailure, resp.Status)
		assert.Contains(t, resp.Message, "missing-multus-cm")

		fn := templateValuesFunc(v1alpha1.CNI{Provider: v1alpha1.CNIProviderCilium}, true)
		_, err := fn(nil, "daemonConfig: not-a-map\n")
		require.ErrorContains(t, err, "daemonConfig")

		_, err = fn(nil, "resources: not-a-map\n")
		require.ErrorContains(t, err, "resources")

		_, err = fn(nil, "resources:\n  limits: not-a-map\n")
		require.ErrorContains(t, err, "resources.limits")
	})
}
