// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cilium

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	"k8s.io/apimachinery/pkg/util/yaml"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"

	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	capiutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/utils"
)

// TemplateValues renders a Cilium Helm values template with CAREN's supported template inputs.
func TemplateValues(cluster *clusterv1.Cluster, text string) (string, error) {
	kubeProxyIsDisabled, err := apivariables.KubeProxyIsDisabled(cluster)
	if err != nil {
		return "", fmt.Errorf("failed to check if kube-proxy is disabled: %w", err)
	}

	funcMap := template.FuncMap{
		"trimPrefix": strings.TrimPrefix,
	}
	ciliumTemplate, err := template.New("").Funcs(funcMap).Parse(text)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	type input struct {
		Provider                   string
		ControlPlaneEndpoint       clusterv1.APIEndpoint
		EnableKubeProxyReplacement bool
	}

	// Assume when kube-proxy is disabled, we should enable Cilium's kube-proxy replacement feature.
	templateInput := input{
		EnableKubeProxyReplacement: kubeProxyIsDisabled,
		Provider:                   capiutils.GetProvider(cluster),
		ControlPlaneEndpoint:       cluster.Spec.ControlPlaneEndpoint,
	}

	var b bytes.Buffer
	err = ciliumTemplate.Execute(&b, templateInput)
	if err != nil {
		return "", fmt.Errorf(
			"failed templating Cilium values: %w",
			err,
		)
	}

	return b.String(), nil
}

func templateValues(cluster *clusterv1.Cluster, text string) (string, error) {
	return TemplateValues(cluster, text)
}

type cniExclusivityValues struct {
	CNI *struct {
		Exclusive *bool `json:"exclusive"`
	} `json:"cni"`
}

// ValidateNonExclusiveCNIForMultus verifies that rendered Cilium Helm values explicitly set
// cni.exclusive: false so Cilium does not overwrite Multus's CNI configuration on cluster nodes.
func ValidateNonExclusiveCNIForMultus(renderedValues, namespace, configMapName string) error {
	parsed := &cniExclusivityValues{}
	if err := yaml.Unmarshal([]byte(renderedValues), parsed); err != nil {
		return fmt.Errorf(
			"failed to unmarshal Cilium values from ConfigMap %s/%s: %w",
			namespace,
			configMapName,
			err,
		)
	}
	if parsed.CNI == nil || parsed.CNI.Exclusive == nil || *parsed.CNI.Exclusive {
		return fmt.Errorf(
			"cilium ConfigMap %s/%s must set 'cni.exclusive: false' when Multus is active "+
				"(Cilium defaults 'cni.exclusive' to true, which overwrites Multus CNI configuration)",
			namespace,
			configMapName,
		)
	}
	return nil
}

// https://docs.cilium.io/en/stable/operations/upgrade/#running-pre-flight-check-required
func preflightTemplateValues(cluster *clusterv1.Cluster, text string) (string, error) {
	kubeProxyIsDisabled, err := apivariables.KubeProxyIsDisabled(cluster)
	if err != nil {
		return "", fmt.Errorf("failed to check if kube-proxy is disabled: %w", err)
	}

	funcMap := template.FuncMap{
		"trimPrefix": strings.TrimPrefix,
	}
	ciliumPreflightTemplate, err := template.New("").Funcs(funcMap).Parse(text)
	if err != nil {
		return "", fmt.Errorf("failed to parse cilium preflight template: %w", err)
	}

	type input struct {
		ControlPlaneEndpoint       clusterv1.APIEndpoint
		EnableKubeProxyReplacement bool
	}

	// Assume when kube-proxy is disabled, we should enable Cilium's kube-proxy replacement feature.
	templateInput := input{
		ControlPlaneEndpoint:       cluster.Spec.ControlPlaneEndpoint,
		EnableKubeProxyReplacement: kubeProxyIsDisabled,
	}

	var b bytes.Buffer
	err = ciliumPreflightTemplate.Execute(&b, templateInput)
	if err != nil {
		return "", fmt.Errorf(
			"failed templating Cilium preflight values: %w",
			err,
		)
	}

	return b.String(), nil
}
