// Copyright 2024 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package multus

import (
	"bytes"
	"fmt"
	"text/template"

	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/yaml"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/cni"
)

// templateValuesFunc renders the Multus values template with ReadinessSocketPath.
// When isCustomValues is true, it also ensures CAREN's operational defaults
// (daemonConfig.readinessIndicatorFile and resources.limits.memory: null) remain set
// unless explicitly configured by the operator.
func templateValuesFunc(
	cniVar v1alpha1.CNI,
	isCustomValues bool,
) func(*clusterv1.Cluster, string) (string, error) {
	return func(_ *clusterv1.Cluster, valuesTemplate string) (string, error) {
		readinessSocketPath, err := cni.ReadinessSocketPath(cniVar.Provider)
		if err != nil {
			return "", fmt.Errorf("failed to get readiness socket path for CNI provider %s: %w", cniVar.Provider, err)
		}

		t, err := template.New("").Parse(valuesTemplate)
		if err != nil {
			return "", fmt.Errorf("failed to parse Multus values template: %w", err)
		}

		type input struct {
			ReadinessSocketPath string
		}

		var b bytes.Buffer
		if err := t.Execute(&b, input{ReadinessSocketPath: readinessSocketPath}); err != nil {
			return "", fmt.Errorf("failed to template Multus values: %w", err)
		}

		if !isCustomValues {
			return b.String(), nil
		}

		return mergeCustomMultusValuesWithDefaults(b.Bytes(), readinessSocketPath)
	}
}

func mergeCustomMultusValuesWithDefaults(renderedYAML []byte, readinessSocketPath string) (string, error) {
	var values map[string]any
	if err := yaml.Unmarshal(renderedYAML, &values); err != nil {
		return "", fmt.Errorf("failed to unmarshal custom Multus values YAML: %w", err)
	}
	if values == nil {
		values = make(map[string]any)
	}

	daemonCfg, err := ensureSubMap(values, "daemonConfig")
	if err != nil {
		return "", err
	}
	if existing, exists := daemonCfg["readinessIndicatorFile"]; !exists || existing == nil {
		daemonCfg["readinessIndicatorFile"] = readinessSocketPath
	} else if _, ok := existing.(string); !ok {
		return "", fmt.Errorf("daemonConfig.readinessIndicatorFile must be a string, got %T", existing)
	}

	// Preserve CAREN's resources.limits.memory: null override unless the operator explicitly set
	// resources.limits.memory, avoiding silent inheritance of the chart's 256Mi limit (PR #1623).
	resources, err := ensureSubMap(values, "resources")
	if err != nil {
		return "", err
	}
	limits, err := ensureSubMap(resources, "limits")
	if err != nil {
		return "", fmt.Errorf("resources.limits: %w", err)
	}
	if _, exists := limits["memory"]; !exists {
		limits["memory"] = nil
	}

	out, err := yaml.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("failed to marshal merged Multus values YAML: %w", err)
	}
	return string(out), nil
}

func ensureSubMap(parent map[string]any, key string) (map[string]any, error) {
	raw, exists := parent[key]
	if !exists || raw == nil {
		sub := make(map[string]any)
		parent[key] = sub
		return sub, nil
	}
	sub, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a YAML mapping, got %T", key, raw)
	}
	return sub, nil
}
