// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"fmt"
	"net/http"

	v1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/cni"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/cni/cilium"
)

type advancedCiliumConfigurationValidator struct {
	client  ctrlclient.Client
	decoder admission.Decoder
}

func NewAdvancedCiliumConfigurationValidator(
	client ctrlclient.Client, decoder admission.Decoder,
) *advancedCiliumConfigurationValidator {
	return &advancedCiliumConfigurationValidator{
		client:  client,
		decoder: decoder,
	}
}

func (a *advancedCiliumConfigurationValidator) Validator() admission.HandlerFunc {
	return a.validate
}

func (a *advancedCiliumConfigurationValidator) validate(
	ctx context.Context,
	req admission.Request,
) admission.Response {
	if req.Operation == v1.Delete {
		return admission.Allowed("")
	}

	cluster := &clusterv1.Cluster{}
	if err := a.decoder.Decode(req, cluster); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	if !cluster.Spec.Topology.IsDefined() {
		return admission.Allowed("")
	}

	clusterConfig, err := variables.UnmarshalClusterConfigVariable(cluster.Spec.Topology.Variables)
	if err != nil {
		return admission.Denied(
			fmt.Errorf("failed to unmarshal cluster topology variable %q: %w",
				v1alpha1.ClusterConfigVariableName,
				err).Error(),
		)
	}
	if clusterConfig == nil || clusterConfig.Addons == nil || clusterConfig.Addons.CNI == nil {
		return admission.Allowed("")
	}

	cniCfg := clusterConfig.Addons.CNI
	if cniCfg.Provider != v1alpha1.CNIProviderCilium ||
		cniCfg.Strategy == v1alpha1.AddonStrategyClusterResourceSet ||
		cniCfg.Values == nil || cniCfg.Values.SourceRef == nil {
		return admission.Allowed("")
	}

	needKPRCheck := !hasSkipAnnotation(cluster) &&
		clusterConfig.KubeProxy != nil &&
		clusterConfig.KubeProxy.Mode == v1alpha1.KubeProxyModeDisabled

	needMultusCheck, err := cni.IsMultusActive(ctx, a.client, cluster, cniCfg)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}

	if !needKPRCheck && !needMultusCheck {
		return admission.Allowed("")
	}

	templatedValues, found, err := getTemplatedCiliumValues(ctx, a.client, cluster, cniCfg)
	if err != nil {
		return admission.Denied(err.Error())
	}
	if !found {
		return admission.Allowed("")
	}

	configMapName := cniCfg.Values.SourceRef.Name
	if needKPRCheck {
		if err := validateCiliumKubeProxyReplacement(templatedValues, cluster.Namespace, configMapName); err != nil {
			return admission.Denied(err.Error())
		}
	}
	if needMultusCheck {
		if err := cilium.ValidateNonExclusiveCNIForMultus(
			templatedValues,
			cluster.Namespace,
			configMapName,
		); err != nil {
			return admission.Denied(err.Error())
		}
	}

	return admission.Allowed("")
}

func hasSkipAnnotation(cluster *clusterv1.Cluster) bool {
	if cluster.Annotations == nil {
		return false
	}
	val, ok := cluster.Annotations[v1alpha1.SkipCiliumKubeProxyReplacementValidation]
	return ok && val == "true"
}

type ciliumValues struct {
	KubeProxyReplacement bool `json:"kubeProxyReplacement"`
}

// getTemplatedCiliumValues retrieves and templates the Cilium values.yaml from a ConfigMap.
// Returns found=false if the ConfigMap or values.yaml key does not exist.
func getTemplatedCiliumValues(
	ctx context.Context,
	client ctrlclient.Client,
	cluster *clusterv1.Cluster,
	cniCfg *v1alpha1.CNI,
) (templatedValues string, found bool, err error) {
	configMapName := cniCfg.Values.SourceRef.Name
	configMapNamespace := cluster.Namespace

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: configMapNamespace,
			Name:      configMapName,
		},
	}

	if err := client.Get(ctx, ctrlclient.ObjectKeyFromObject(configMap), configMap); err != nil {
		if err = ctrlclient.IgnoreNotFound(err); err != nil {
			return "", false, fmt.Errorf("failed to get ConfigMap %s/%s: %w", configMapNamespace, configMapName, err)
		}
		return "", false, nil
	}

	valuesYAML, ok := configMap.Data["values.yaml"]
	if !ok {
		return "", false, nil
	}

	templatedValues, err = cilium.TemplateValues(cluster, valuesYAML)
	if err != nil {
		return "", false, fmt.Errorf(
			"failed to template Cilium values from ConfigMap %s/%s: %w",
			configMapNamespace,
			configMapName,
			err,
		)
	}

	return templatedValues, true, nil
}

func validateCiliumKubeProxyReplacement(templatedValues, namespace, configMapName string) error {
	values := &ciliumValues{}
	if err := yaml.Unmarshal([]byte(templatedValues), values); err != nil {
		return fmt.Errorf(
			"failed to unmarshal Cilium values from ConfigMap %s/%s: %w",
			namespace,
			configMapName,
			err,
		)
	}
	if !values.KubeProxyReplacement {
		return fmt.Errorf(
			"kube-proxy is disabled, but Cilium ConfigMap %s/%s does not have 'kubeProxyReplacement' enabled",
			namespace,
			configMapName,
		)
	}

	return nil
}
