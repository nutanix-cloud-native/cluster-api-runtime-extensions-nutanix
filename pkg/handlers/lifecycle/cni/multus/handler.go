// Copyright 2024 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package multus

import (
	"context"
	"fmt"

	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	commonhandlers "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/lifecycle"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/addons"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/cni"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/config"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
	handlersutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/utils"
)

const (
	defaultMultusNamespace = metav1.NamespaceSystem
)

type MultusConfig struct {
	*options.GlobalOptions

	helmAddonConfig *addons.HelmAddonConfig
}

func NewMultusConfig(globalOptions *options.GlobalOptions) *MultusConfig {
	return &MultusConfig{
		GlobalOptions: globalOptions,
		helmAddonConfig: addons.NewHelmAddonConfig(
			"default-multus-values-template",
			defaultMultusNamespace,
			cni.DefaultMultusReleaseName,
		),
	}
}

func (m *MultusConfig) AddFlags(prefix string, flags *pflag.FlagSet) {
	m.helmAddonConfig.AddFlags(prefix+".helm-addon", flags)
}

type MultusHandler struct {
	client              ctrlclient.Client
	config              *MultusConfig
	helmChartInfoGetter *config.HelmChartGetter
}

var (
	_ commonhandlers.Named                   = &MultusHandler{}
	_ lifecycle.AfterControlPlaneInitialized = &MultusHandler{}
	_ lifecycle.BeforeClusterUpgrade         = &MultusHandler{}
)

func New(
	c ctrlclient.Client,
	cfg *MultusConfig,
	helmChartInfoGetter *config.HelmChartGetter,
) *MultusHandler {
	return &MultusHandler{
		client:              c,
		config:              cfg,
		helmChartInfoGetter: helmChartInfoGetter,
	}
}

func (m *MultusHandler) Name() string {
	return "MultusHandler"
}

func (m *MultusHandler) AfterControlPlaneInitialized(
	ctx context.Context,
	req *runtimehooksv1.AfterControlPlaneInitializedRequest,
	resp *runtimehooksv1.AfterControlPlaneInitializedResponse,
) {
	cluster := &req.Cluster
	commonResponse := &runtimehooksv1.CommonResponse{}
	m.apply(ctx, cluster, commonResponse)
	resp.Status = commonResponse.GetStatus()
	resp.Message = commonResponse.GetMessage()
}

func (m *MultusHandler) BeforeClusterUpgrade(
	ctx context.Context,
	req *runtimehooksv1.BeforeClusterUpgradeRequest,
	resp *runtimehooksv1.BeforeClusterUpgradeResponse,
) {
	cluster := &req.Cluster
	commonResponse := &runtimehooksv1.CommonResponse{}
	m.apply(ctx, cluster, commonResponse)
	resp.Status = commonResponse.GetStatus()
	resp.Message = commonResponse.GetMessage()
}

func (m *MultusHandler) apply(
	ctx context.Context,
	cluster *clusterv1.Cluster,
	resp *runtimehooksv1.CommonResponse,
) {
	clusterKey := ctrlclient.ObjectKeyFromObject(cluster)
	log := ctrl.LoggerFrom(ctx).WithValues("cluster", clusterKey)

	varMap := variables.ClusterVariablesToVariablesMap(cluster.Spec.Topology.Variables)
	cniVar, err := variables.Get[v1alpha1.CNI](
		varMap,
		v1alpha1.ClusterConfigVariableName,
		"addons",
		v1alpha1.CNIVariableName,
	)
	if err != nil {
		if variables.IsNotFoundError(err) {
			log.V(5).Info("No CNI specified in cluster config. Skipping Multus deployment.")
			return
		}
		log.Error(err, "failed to read CNI configuration from cluster definition")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("failed to read CNI configuration: %v", err))
		return
	}

	if cniVar.Multus == nil {
		if !cni.SupportsBrownfieldImplicitMultus(cluster) {
			log.V(5).Info("Multus is not enabled in cluster config. Skipping Multus deployment.")
			return
		}

		hcpKey, active, err := cni.HasActiveMultusHelmChartProxy(ctx, m.client, cluster)
		if err != nil {
			log.Error(err, "failed to check brownfield Multus HelmChartProxy")
			resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
			resp.SetMessage(fmt.Sprintf("failed to check existing Multus deployment: %v", err))
			return
		}
		if !active {
			log.V(5).Info("Multus is not enabled and no active brownfield Multus HelmChartProxy exists. Skipping.")
			return
		}

		log.Info(
			"Reconciling brownfield implicit Multus deployment with default configuration",
			"helmChartProxy",
			hcpKey,
			"cniProvider",
			cniVar.Provider,
		)
	} else {
		log.Info("Deploying opted-in Multus addon", "cniProvider", cniVar.Provider)
	}

	helmChart, err := m.helmChartInfoGetter.For(ctx, log, config.Multus)
	if err != nil {
		log.Error(err, "failed to get configmap with helm settings")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("failed to get configuration to create helm addon: %v", err))
		return
	}

	targetNamespace := m.config.DefaultsNamespace()
	addonCfg := m.config.helmAddonConfig
	isCustomValues := cniVar.Multus != nil && cniVar.Multus.Values != nil && cniVar.Multus.Values.SourceRef != nil

	if isCustomValues {
		sourceRef := cniVar.Multus.Values.SourceRef
		targetNamespace = cluster.Namespace
		addonCfg = addons.NewHelmAddonConfig(
			sourceRef.Name,
			defaultMultusNamespace,
			cni.DefaultMultusReleaseName,
		)

		if err := handlersutils.EnsureClusterOwnerReferenceForObject(
			ctx,
			m.client,
			corev1.TypedLocalObjectReference{
				Kind: sourceRef.Kind,
				Name: sourceRef.Name,
			},
			cluster,
		); err != nil {
			log.Error(
				err,
				"error updating Cluster's owner reference on Multus helm values source object",
				"name",
				sourceRef.Name,
				"kind",
				sourceRef.Kind,
			)
			resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
			resp.SetMessage(
				fmt.Sprintf("failed to set Cluster's owner reference on Multus helm values source object: %v", err),
			)
			return
		}
	}

	strategy := addons.NewHelmAddonApplier(addonCfg, m.client, helmChart).
		WithValueTemplater(templateValuesFunc(cniVar, isCustomValues)).
		WithDefaultWaiter()

	if err := strategy.Apply(ctx, cluster, targetNamespace, log); err != nil {
		log.Error(err, "failed to deploy Multus")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("failed to deploy Multus: %v", err))
		return
	}

	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
	resp.SetMessage("Multus deployed successfully")
}
