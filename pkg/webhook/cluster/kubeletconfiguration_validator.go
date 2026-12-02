// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"time"

	v1 "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
)

const defaultImageMinimumGCAge = 2 * time.Minute

// evictionThresholdPattern validates eviction threshold values: number with optional decimal,
// optional percentage or binary unit suffix (Ki, Mi, Gi, Ti).
var evictionThresholdPattern = regexp.MustCompile(`^\d+(\.\d+)?(%|Ki|Mi|Gi|Ti)?$`)

type kubeletConfigurationValidator struct {
	client  ctrlclient.Client
	decoder admission.Decoder
}

func NewKubeletConfigurationValidator(
	client ctrlclient.Client, decoder admission.Decoder,
) *kubeletConfigurationValidator {
	return &kubeletConfigurationValidator{
		client:  client,
		decoder: decoder,
	}
}

func (k *kubeletConfigurationValidator) Validator() admission.HandlerFunc {
	return k.validate
}

func (k *kubeletConfigurationValidator) validate(
	ctx context.Context,
	req admission.Request,
) admission.Response {
	if req.Operation == v1.Delete {
		return admission.Allowed("")
	}

	cluster := &clusterv1.Cluster{}
	if err := k.decoder.Decode(req, cluster); err != nil {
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

	var warnings []string

	cfgsToValidate := []struct {
		cfg  *v1alpha1.KubeletConfiguration
		path string
	}{}

	if clusterConfig != nil && clusterConfig.ControlPlane != nil {
		cfgsToValidate = append(cfgsToValidate, struct {
			cfg  *v1alpha1.KubeletConfiguration
			path string
		}{
			clusterConfig.ControlPlane.KubeletConfiguration,
			"clusterConfig.controlPlane.kubeletConfiguration",
		})
	}

	defaultWorkerConfig, err := variables.UnmarshalWorkerConfigVariable(
		cluster.Spec.Topology.Variables,
	)
	if err != nil {
		return admission.Denied(
			fmt.Errorf(
				"failed to unmarshal cluster topology variable %q: %w",
				v1alpha1.WorkerConfigVariableName,
				err,
			).Error(),
		)
	}
	if defaultWorkerConfig != nil {
		cfgsToValidate = append(cfgsToValidate, struct {
			cfg  *v1alpha1.KubeletConfiguration
			path string
		}{
			defaultWorkerConfig.KubeletConfiguration,
			"workerConfig.kubeletConfiguration",
		})
	}

	for i := range cluster.Spec.Topology.Workers.MachineDeployments {
		md := cluster.Spec.Topology.Workers.MachineDeployments[i]
		mdWorkerConfigPath := fmt.Sprintf(
			"workers.machineDeployments[%q].variables.overrides[workerConfig].kubeletConfiguration",
			md.Name,
		)

		var workerConfig *variables.WorkerNodeConfigSpec
		if len(md.Variables.Overrides) > 0 {
			workerConfig, err = variables.UnmarshalWorkerConfigVariable(md.Variables.Overrides)
			if err != nil {
				return admission.Denied(
					fmt.Errorf(
						"failed to unmarshal worker overrides variable %q for machineDeployment %q: %w",
						v1alpha1.WorkerConfigVariableName,
						md.Name,
						err,
					).Error(),
				)
			}
		}

		cfgPath := mdWorkerConfigPath
		if workerConfig == nil {
			workerConfig = defaultWorkerConfig
			cfgPath = "workerConfig.kubeletConfiguration"
		}

		// skip validation, if no config on MachineDeployment or global worker config
		if workerConfig == nil {
			continue
		}

		cfgsToValidate = append(cfgsToValidate, struct {
			cfg  *v1alpha1.KubeletConfiguration
			path string
		}{
			workerConfig.KubeletConfiguration,
			cfgPath,
		})
	}

	for _, entry := range cfgsToValidate {
		if entry.cfg == nil {
			continue
		}
		if err := validateKubeletConfig(entry.cfg, entry.path); err != nil {
			return admission.Denied(err.Error())
		}
	}

	hasControlPlaneMaxParallel := clusterConfig != nil &&
		clusterConfig.ControlPlane != nil &&
		clusterConfig.ControlPlane.KubeletConfiguration != nil &&
		clusterConfig.ControlPlane.KubeletConfiguration.MaxParallelImagePulls != nil
	hasWorkerMaxParallel := false
	for _, entry := range cfgsToValidate {
		if entry.path == "clusterConfig.controlPlane.kubeletConfiguration" || entry.cfg == nil {
			continue
		}
		if entry.cfg.MaxParallelImagePulls != nil {
			hasWorkerMaxParallel = true
			break
		}
	}
	if clusterConfig != nil &&
		clusterConfig.MaxParallelImagePullsPerNode != nil &&
		(hasControlPlaneMaxParallel || hasWorkerMaxParallel) {
		warnings = append(
			warnings,
			"both maxParallelImagePullsPerNode and "+
				"kubeletConfiguration.maxParallelImagePulls are set; "+
				"maxParallelImagePullsPerNode will be ignored",
		)
	}

	if len(warnings) > 0 {
		return admission.Allowed("").WithWarnings(warnings...)
	}
	return admission.Allowed("")
}

func hasCPUReservation(reserved map[string]resource.Quantity) bool {
	if reserved == nil {
		return false
	}
	_, ok := reserved["cpu"]
	return ok
}

func validateKubeletConfig(cfg *v1alpha1.KubeletConfiguration, path string) error {
	if cfg.AutomaticReservations != nil {
		if len(cfg.SystemReserved) > 0 ||
			len(cfg.KubeReserved) > 0 ||
			len(cfg.EvictionHard) > 0 {
			return fmt.Errorf(
				"%s: automaticReservations cannot be combined with systemReserved, kubeReserved, or evictionHard",
				path,
			)
		}
	}

	if cfg.CPUManagerPolicy != nil &&
		*cfg.CPUManagerPolicy == v1alpha1.CPUManagerPolicyStatic {
		hasCPU := hasCPUReservation(cfg.SystemReserved) ||
			hasCPUReservation(cfg.KubeReserved)
		if !hasCPU {
			return fmt.Errorf(
				"%s: cpuManagerPolicy 'static' requires CPU reservation in systemReserved or kubeReserved",
				path,
			)
		}
	}

	if err := validateEvictionThresholds(
		cfg.EvictionHard, path+".evictionHard",
	); err != nil {
		return err
	}
	if err := validateEvictionThresholds(
		cfg.EvictionSoft, path+".evictionSoft",
	); err != nil {
		return err
	}

	if err := validateImageGCAges(cfg, path); err != nil {
		return err
	}

	return nil
}

func validateImageGCAges(cfg *v1alpha1.KubeletConfiguration, path string) error {
	if cfg.ImageMinimumGCAge != nil && cfg.ImageMinimumGCAge.Duration <= 0 {
		return fmt.Errorf("%s.imageMinimumGCAge: must be greater than 0s", path)
	}
	if cfg.ImageMaximumGCAge == nil {
		return nil
	}
	if cfg.ImageMaximumGCAge.Duration < 0 {
		return fmt.Errorf("%s.imageMaximumGCAge: must not be negative", path)
	}
	if cfg.ImageMaximumGCAge.Duration == 0 {
		return nil
	}

	if cfg.ImageMinimumGCAge != nil {
		if cfg.ImageMaximumGCAge.Duration <= cfg.ImageMinimumGCAge.Duration {
			return fmt.Errorf(
				"%s: imageMaximumGCAge (%s) must be greater than imageMinimumGCAge (%s)",
				path,
				cfg.ImageMaximumGCAge.Duration,
				cfg.ImageMinimumGCAge.Duration,
			)
		}
		return nil
	}

	if cfg.ImageMaximumGCAge.Duration <= defaultImageMinimumGCAge {
		return fmt.Errorf(
			"%s: imageMaximumGCAge (%s) must be greater than default imageMinimumGCAge (%s)",
			path,
			cfg.ImageMaximumGCAge.Duration,
			defaultImageMinimumGCAge,
		)
	}
	return nil
}

func validateEvictionThresholds(thresholds map[string]string, fieldPath string) error {
	if thresholds == nil {
		return nil
	}
	for signal, val := range thresholds {
		if !evictionThresholdPattern.MatchString(val) {
			return fmt.Errorf(
				"%s: invalid eviction threshold value %q for signal %q: "+
					"must be a percentage or resource quantity",
				fieldPath, val, signal,
			)
		}
	}
	return nil
}
