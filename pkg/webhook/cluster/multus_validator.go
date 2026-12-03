// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"fmt"
	"net/http"

	v1 "k8s.io/api/admission/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/cni"
)

type multusValidator struct {
	client  ctrlclient.Reader
	decoder admission.Decoder
}

func NewMultusValidator(client ctrlclient.Reader, decoder admission.Decoder) *multusValidator {
	return &multusValidator{
		client:  client,
		decoder: decoder,
	}
}

func (a *multusValidator) Validator() admission.HandlerFunc {
	return a.validate
}

func (a *multusValidator) validate(ctx context.Context, req admission.Request) admission.Response {
	if req.Operation != v1.Update {
		return admission.Allowed("")
	}

	cluster := &clusterv1.Cluster{}
	if err := a.decoder.Decode(req, cluster); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if !cluster.Spec.Topology.IsDefined() {
		return admission.Allowed("")
	}

	oldCluster := &clusterv1.Cluster{}
	if err := a.decoder.DecodeRaw(req.OldObject, oldCluster); err != nil {
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("failed to decode old cluster: %w", err))
	}
	if !oldCluster.Spec.Topology.IsDefined() {
		return admission.Allowed("")
	}

	oldCfg, err := apivariables.UnmarshalClusterConfigVariable(oldCluster.Spec.Topology.Variables)
	if err != nil {
		// Allow updates that repair previously invalid cluster variables.
		return admission.Allowed("")
	}
	if !hasExplicitMultus(oldCfg) {
		return admission.Allowed("")
	}

	newCfg, err := apivariables.UnmarshalClusterConfigVariable(cluster.Spec.Topology.Variables)
	if err != nil {
		return admission.Denied(
			fmt.Errorf("failed to unmarshal cluster topology variable %q: %w",
				v1alpha1.ClusterConfigVariableName,
				err).Error(),
		)
	}
	if hasExplicitMultus(newCfg) {
		return admission.Allowed("")
	}

	hcpKey, active, err := cni.HasActiveMultusHelmChartProxy(ctx, a.client, cluster)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	if active {
		return admission.Denied(
			fmt.Sprintf(
				"cannot remove clusterConfig.addons.cni.multus while HelmChartProxy %s exists; "+
					"delete the HelmChartProxy first to uninstall Multus, then remove addons.cni.multus",
				hcpKey,
			),
		)
	}

	return admission.Allowed("")
}

func hasExplicitMultus(cfg *apivariables.ClusterConfigSpec) bool {
	return cfg != nil && cfg.Addons != nil && cfg.Addons.CNI != nil && cfg.Addons.CNI.Multus != nil
}
