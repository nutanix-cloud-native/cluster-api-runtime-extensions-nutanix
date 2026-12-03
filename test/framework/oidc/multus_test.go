// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/generic/mutation/kubeadm/authentication"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/generic/mutation/kubeadm/serviceaccountissuer"
)

func TestEnableMultusInClusterTemplate(t *testing.T) {
	t.Parallel()

	bundle, err := NewBundle("10.128.0.12")
	require.NoError(t, err)
	sai := DefaultE2EServiceAccountIssuer()

	for _, rel := range []string{
		"examples/capi-quick-start/aws-cluster-cilium-helm-addon.yaml",
		"examples/capi-quick-start/docker-cluster-cilium-helm-addon.yaml",
		"examples/capi-quick-start/nutanix-cluster-cilium-helm-addon.yaml",
	} {
		t.Run(filepath.Base(rel), func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.Join("..", "..", "..", rel))
			require.NoError(t, err)

			// Verify quick-start manifests stay opt-in (no pre-populated multus).
			assert.NotContains(t, string(raw), "multus:")

			withAuth, err := EnableAuthenticationInClusterTemplate(raw, bundle.AuthenticationConfig())
			require.NoError(t, err)
			withSAI, err := EnableServiceAccountIssuerInClusterTemplate(withAuth, sai)
			require.NoError(t, err)
			patched, err := EnableMultusInClusterTemplate(withSAI)
			require.NoError(t, err)

			assert.Contains(t, string(patched), `"${WORKER_MACHINE_COUNT}"`)

			docs := strings.Split(string(patched), "\n---\n")
			var clusterDoc string
			for _, d := range docs {
				if strings.Contains(d, "kind: Cluster\n") {
					clusterDoc = d
					break
				}
			}
			require.NotEmpty(t, clusterDoc)
			obj := map[string]any{}
			require.NoError(t, sigsyaml.Unmarshal([]byte(clusterDoc), &obj))
			vars, found, err := unstructured.NestedSlice(obj, "spec", "topology", "variables")
			require.NoError(t, err)
			require.True(t, found)

			foundMultus := false
			for _, item := range vars {
				m, ok := item.(map[string]any)
				if !ok || m["name"] != v1alpha1.ClusterConfigVariableName {
					continue
				}
				_, hasAuth, err := unstructured.NestedSlice(m, "value", authentication.VariableName, "jwt")
				require.NoError(t, err)
				assert.True(t, hasAuth, "expected authentication config to be preserved")

				gotIssuer, hasSAI, err := unstructured.NestedString(
					m, "value", serviceaccountissuer.VariableName, "issuer",
				)
				require.NoError(t, err)
				assert.True(t, hasSAI, "expected serviceAccountIssuer config to be preserved")
				assert.Equal(t, DefaultServiceAccountIssuerURL, gotIssuer)

				gotProvider, hasCNI, err := unstructured.NestedString(m, "value", "addons", "cni", "provider")
				require.NoError(t, err)
				assert.True(t, hasCNI)
				assert.Equal(t, v1alpha1.CNIProviderCilium, gotProvider)

				multusMap, hasMultus, err := unstructured.NestedMap(m, "value", "addons", "cni", "multus")
				require.NoError(t, err)
				assert.True(t, hasMultus, "expected addons.cni.multus to be injected")
				assert.Empty(t, multusMap)
				foundMultus = true
			}
			assert.True(t, foundMultus)
		})
	}

	t.Run("errors when Cluster template has no addons.cni configured", func(t *testing.T) {
		t.Parallel()
		const noCNICluster = `apiVersion: cluster.x-k8s.io/v1beta2
kind: Cluster
metadata:
  name: test
spec:
  topology:
    classRef:
      name: quick-start
`
		_, err := EnableMultusInClusterTemplate([]byte(noCNICluster))
		require.ErrorContains(t, err, "addons.cni")
	})
}
