// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
)

func TestHandlersAddFlags_Multus(t *testing.T) {
	t.Parallel()

	globalOpts := options.NewGlobalOptions()
	h := New(globalOpts)

	flagSet := pflag.NewFlagSet("test", pflag.ContinueOnError)
	h.AddFlags(flagSet)

	flag := flagSet.Lookup("cni.multus.helm-addon.default-values-template-configmap-name")
	require.NotNil(t, flag, "expected cni.multus default-values-template-configmap-name flag to be registered")
	assert.Equal(t, "default-multus-values-template", flag.DefValue)

	require.NoError(t, flagSet.Parse([]string{
		"--cni.multus.helm-addon.default-values-template-configmap-name=custom-default-multus-template",
	}))
	assert.Equal(t, "custom-default-multus-template", flag.Value.String())
}

func TestDeploymentTemplate_MultusFlagAndValuesTemplate(t *testing.T) {
	t.Parallel()

	helmBin, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm not found in PATH")
	}

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	chartDir := filepath.Join(
		filepath.Dir(thisFile),
		"..", "..", "..",
		"charts", "cluster-api-runtime-extensions-nutanix",
	)

	deployCmd := exec.CommandContext(
		t.Context(),
		helmBin,
		"template",
		chartDir,
		"--show-only", "templates/deployment.yaml",
		"--set", "hooks.cni.multus.helmAddonStrategy.defaultValueTemplateConfigMap.name=my-multus-template",
	)
	deployOut, err := deployCmd.CombinedOutput()
	require.NoError(t, err, "helm template deployment.yaml failed:\n%s", string(deployOut))
	assert.Contains(
		t,
		string(deployOut),
		"--cni.multus.helm-addon.default-values-template-configmap-name=my-multus-template",
	)

	multusCMCmd := exec.CommandContext(
		t.Context(),
		helmBin,
		"template",
		chartDir,
		"--show-only", "templates/cni/multus/manifests/helm-addon-installation.yaml",
	)
	multusCMOut, err := multusCMCmd.CombinedOutput()
	require.NoError(t, err, "helm template multus ConfigMap failed:\n%s", string(multusCMOut))
	assert.Contains(t, string(multusCMOut), "readinessIndicatorFile:")
	assert.Contains(t, string(multusCMOut), "memory: null")
	assert.NotContains(t, string(multusCMOut), "cni-readiness-sock")
	assert.NotContains(t, string(multusCMOut), "volumes:")
	assert.NotContains(t, string(multusCMOut), "volumeMounts:")
}
