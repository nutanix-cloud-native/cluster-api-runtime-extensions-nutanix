// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vsphere_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func TestQuickStartPreservesQuotedInputs(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../../../examples/capi-quick-start/vsphere-cluster-cilium-helm-addon.yaml")
	require.NoError(t, err)

	inputs := map[string]string{
		"CLUSTER_NAME":                "demo",
		"KUBERNETES_VERSION":          "v1.36.2",
		"CONTROL_PLANE_MACHINE_COUNT": "1",
		"WORKER_MACHINE_COUNT":        "1",
		"VSPHERE_SERVER":              "vcenter.example.com",
		"VSPHERE_TLS_THUMBPRINT":      "AA:BB:CC:DD",
		"CONTROL_PLANE_ENDPOINT_IP":   "192.0.2.10",
		"VSPHERE_TEMPLATE":            "ubuntu",
		"VSPHERE_DATACENTER":          "0123",
		"VSPHERE_NETWORK":             "dc: one #1",
		"VSPHERE_USERNAME":            "user # name",
		"VSPHERE_PASSWORD":            "secret # suffix",
	}
	rendered := string(raw)
	for key, value := range inputs {
		rendered = strings.ReplaceAll(rendered, "${"+key+"}", value)
	}
	require.NotContains(t, rendered, "${")

	var cluster, secret map[string]any
	for _, doc := range strings.Split(rendered, "\n---\n") {
		var obj unstructured.Unstructured
		require.NoError(t, yaml.Unmarshal([]byte(doc), &obj.Object))
		switch obj.GetKind() {
		case "Cluster":
			cluster = obj.Object
		case "Secret":
			secret = obj.Object
		}
	}
	require.NotNil(t, cluster)
	require.NotNil(t, secret)

	clusterConfig := variableValue(t, cluster, "clusterConfig")
	workerConfig := variableValue(t, cluster, "workerConfig")

	require.Equal(t, inputs["VSPHERE_DATACENTER"], stringAt(t, clusterConfig,
		"controlPlane", "vsphere", "machineDetails", "datacenter"))
	require.Equal(t, inputs["VSPHERE_DATACENTER"], stringAt(t, workerConfig,
		"vsphere", "machineDetails", "datacenter"))
	require.Equal(t, inputs["VSPHERE_NETWORK"], networkName(t, clusterConfig,
		"controlPlane", "vsphere", "machineDetails", "networks"))
	require.Equal(t, inputs["VSPHERE_NETWORK"], networkName(t, workerConfig,
		"vsphere", "machineDetails", "networks"))
	require.Equal(t, inputs["VSPHERE_SERVER"], stringAt(t, clusterConfig, "vsphere", "server"))
	require.Equal(t, inputs["VSPHERE_TLS_THUMBPRINT"], stringAt(t, clusterConfig, "vsphere", "thumbprint"))
	require.Equal(t, inputs["VSPHERE_TEMPLATE"], stringAt(t, clusterConfig,
		"controlPlane", "vsphere", "machineDetails", "template"))
	require.Equal(t, inputs["CONTROL_PLANE_ENDPOINT_IP"], stringAt(t, clusterConfig,
		"vsphere", "controlPlaneEndpoint", "host"))
	require.Equal(t, "demo-vsphere-credentials", stringAt(t, clusterConfig,
		"vsphere", "credentials", "secretRef", "name"))
	require.Equal(t, inputs["VSPHERE_USERNAME"], stringAt(t, secret, "stringData", "username"))
	require.Equal(t, inputs["VSPHERE_PASSWORD"], stringAt(t, secret, "stringData", "password"))
}

func variableValue(t *testing.T, cluster map[string]any, name string) map[string]any {
	t.Helper()
	vars, found, err := unstructured.NestedSlice(cluster, "spec", "topology", "variables")
	require.NoError(t, err)
	require.True(t, found)
	for _, item := range vars {
		variable, ok := item.(map[string]any)
		require.True(t, ok)
		if variable["name"] != name {
			continue
		}
		value, ok := variable["value"].(map[string]any)
		require.True(t, ok)
		return value
	}
	t.Fatalf("variable %s not found", name)
	return nil
}

func networkName(t *testing.T, obj map[string]any, path ...string) string {
	t.Helper()
	networks, found, err := unstructured.NestedSlice(obj, path...)
	require.NoError(t, err)
	require.True(t, found)
	require.NotEmpty(t, networks)
	first, ok := networks[0].(map[string]any)
	require.True(t, ok)
	name, ok := first["name"].(string)
	require.True(t, ok)
	return name
}

func stringAt(t *testing.T, obj map[string]any, path ...string) string {
	t.Helper()
	value, found, err := unstructured.NestedFieldNoCopy(obj, path...)
	require.NoError(t, err)
	require.True(t, found, "missing %s", strings.Join(path, "."))
	text, ok := value.(string)
	require.Truef(t, ok, "%s is %T, want string", strings.Join(path, "."), value)
	return text
}
