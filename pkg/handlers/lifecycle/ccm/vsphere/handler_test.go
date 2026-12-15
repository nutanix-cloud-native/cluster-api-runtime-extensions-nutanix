// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vsphere

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

func TestMarshalCloudConfig(t *testing.T) {
	t.Parallel()

	datacenters := []string{"dc: one #1", "true", "0123", "-dc", "my dc"}
	for _, datacenter := range datacenters {
		t.Run(datacenter, func(t *testing.T) {
			t.Parallel()
			raw, err := MarshalCloudConfig("vcenter.example.com", "AA:BB", datacenter)
			require.NoError(t, err)

			var parsed cpiConfig
			require.NoError(t, yaml.Unmarshal(raw, &parsed))
			assert.Equal(t, []string{datacenter}, parsed.VCenter["vcenter.example.com"].Datacenters)
			assert.Equal(t, datacenter, parsed.VCenter["vcenter.example.com"].Datacenters[0])
		})
	}
}

func TestMarshalCloudConfigThumbprint(t *testing.T) {
	t.Parallel()

	withThumbprint, err := MarshalCloudConfig("vcenter.example.com", "AA:BB:CC:DD", "dc1")
	require.NoError(t, err)
	var parsed cpiConfig
	require.NoError(t, yaml.Unmarshal(withThumbprint, &parsed))
	assert.Equal(t, "AA:BB:CC:DD", parsed.Global.Thumbprint)
	assert.False(t, parsed.Global.InsecureFlag)
	assert.NotContains(t, string(withThumbprint), "insecureFlag")
	assert.Equal(t, uint(443), parsed.Global.Port)
	assert.Equal(t, cloudSecretName, parsed.Global.SecretName)
	assert.Equal(t, defaultHelmReleaseNamespace, parsed.Global.SecretNamespace)
	assert.NotContains(t, string(withThumbprint), "labels")

	without, err := MarshalCloudConfig("vcenter.example.com", "", "dc1")
	require.NoError(t, err)
	parsed = cpiConfig{}
	require.NoError(t, yaml.Unmarshal(without, &parsed))
	assert.Empty(t, parsed.Global.Thumbprint)
	assert.True(t, parsed.Global.InsecureFlag)
	assert.Contains(t, string(without), "insecureFlag: true")
}

func TestCloudSecretData(t *testing.T) {
	t.Parallel()

	data := cloudSecretData("vcenter.example.com", []byte("user"), []byte("pass"))
	assert.Equal(t, map[string][]byte{
		"server_0":   []byte("vcenter.example.com"),
		"username_0": []byte("user"),
		"password_0": []byte("pass"),
	}, data)
	assert.Len(t, data, 3)
}

func TestCPITagForVersion(t *testing.T) {
	t.Parallel()

	versions := map[string]string{
		"1.33": "v1.33.1",
		"1.34": "v1.34.0",
		"1.35": "v1.35.1",
		"1.36": "v1.36.0",
		"1.37": "v1.37.0",
	}
	for minor, want := range map[string]string{
		"v1.33.0": "v1.33.1",
		"v1.34.9": "v1.34.0",
		"v1.35.3": "v1.35.1",
		"v1.36.2": "v1.36.0",
		"v1.37.0": "v1.37.0",
	} {
		got, err := CPITagForVersion(minor, versions)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}

	_, err := CPITagForVersion("v1.32.1", versions)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "1.32")
}

// cpiConfig uses the cloud-provider-vsphere YAML field names.
type cpiConfig struct {
	Global  cpiGlobal            `yaml:"global"`
	VCenter map[string]cpiCenter `yaml:"vcenter"`
}

type cpiGlobal struct {
	Port            uint   `yaml:"port"`
	SecretName      string `yaml:"secretName"`
	SecretNamespace string `yaml:"secretNamespace"`
	Thumbprint      string `yaml:"thumbprint"`
	InsecureFlag    bool   `yaml:"insecureFlag"`
}

type cpiCenter struct {
	Server      string   `yaml:"server"`
	Datacenters []string `yaml:"datacenters"`
}
