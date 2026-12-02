// Copyright 2024 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package multus

import (
	"context"
	"fmt"

	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	commonhandlers "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/lifecycle"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/variables"
	capiutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/utils"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/addons"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/config"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
	handlersutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/utils"
)

const (
	defaultMultusReleaseName = "multus"
	defaultMultusNamespace   = metav1.NamespaceSystem
	multusOptInAnnotationKey = v1alpha1.APIGroup + "/multus-opt-in"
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
			defaultMultusReleaseName,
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

	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)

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

	targetNamespace := m.config.DefaultsNamespace()
	helmValuesSourceRefName := m.config.helmAddonConfig.DefaultValuesTemplateConfigMapName()

	if cniVar.Multus == nil {
		// Only Nutanix and EKS clusters auto-deployed Multus prior to addons.cni.multus.
		provider := capiutils.GetProvider(cluster)
		if provider != "eks" && provider != "nutanix" {
			log.V(5).Info("Multus is not enabled in cluster config. Skipping Multus deployment.")
			return
		}

		clusterUUID := cluster.Annotations[v1alpha1.ClusterUUIDAnnotationKey]
		if clusterUUID == "" {
			log.V(5).Info("Multus is not enabled in cluster config. Skipping Multus deployment.")
			return
		}

		existingHCP := &caaphv1.HelmChartProxy{}
		hcpKey := ctrlclient.ObjectKey{
			Namespace: cluster.Namespace,
			Name:      fmt.Sprintf("%s-%s", defaultMultusReleaseName, clusterUUID),
		}
		if err := m.client.Get(ctx, hcpKey, existingHCP); err != nil {
			if apierrors.IsNotFound(err) {
				log.V(5).Info("Multus is not enabled in cluster config. Skipping Multus deployment.")
				return
			}
			log.Error(err, "failed to check for existing Multus HelmChartProxy", "helmChartProxy", hcpKey)
			resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
			resp.SetMessage(fmt.Sprintf("failed to check for existing Multus HelmChartProxy: %v", err))
			return
		}

		if existingHCP.Annotations[multusOptInAnnotationKey] == "true" {
			log.Info(
				"addons.cni.multus was removed from an opted-in cluster; skipping Multus reconciliation",
				"helmChartProxy",
				hcpKey,
			)
			return
		}

		log.Info(
			"Pre-existing Multus HelmChartProxy found without addons.cni.multus set; reconciling with default configuration",
			"helmChartProxy",
			hcpKey,
		)
	} else {
		switch cniVar.Multus.Strategy {
		case v1alpha1.AddonStrategyHelmAddon:
		case "":
			resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
			resp.SetMessage("strategy not specified for Multus addon")
			return
		default:
			resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
			resp.SetMessage(fmt.Sprintf("unknown Multus addon deployment strategy %q", cniVar.Multus.Strategy))
			return
		}

		if cniVar.Multus.Values != nil && cniVar.Multus.Values.SourceRef != nil {
			helmValuesSourceRefName = cniVar.Multus.Values.SourceRef.Name
			targetNamespace = cluster.Namespace

			err := handlersutils.EnsureClusterOwnerReferenceForObject(
				ctx,
				m.client,
				corev1.TypedLocalObjectReference{
					Kind: cniVar.Multus.Values.SourceRef.Kind,
					Name: cniVar.Multus.Values.SourceRef.Name,
				},
				cluster,
			)
			if err != nil {
				log.Error(
					err,
					"error updating Cluster's owner reference on Multus helm values source object",
					"name", cniVar.Multus.Values.SourceRef.Name,
					"kind", cniVar.Multus.Values.SourceRef.Kind,
				)
				resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
				resp.SetMessage(fmt.Sprintf(
					"failed to set Cluster's owner reference on Multus helm values source object: %v",
					err,
				))
				return
			}
		}

		log.Info(fmt.Sprintf("Deploying Multus with %s CNI", cniVar.Provider))
	}

	helmChart, err := m.helmChartInfoGetter.For(ctx, log, config.Multus)
	if err != nil {
		log.Error(err, "failed to get configmap with helm settings")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("failed to get configuration to create helm addon: %v", err))
		return
	}

	strategy := addons.NewHelmAddonApplier(
		addons.NewHelmAddonConfig(
			helmValuesSourceRefName,
			defaultMultusNamespace,
			defaultMultusReleaseName,
		),
		m.client,
		helmChart,
	).
		WithValueTemplater(templateValuesFunc(cniVar)).
		WithDefaultWaiter()
	if cniVar.Multus != nil {
		strategy = strategy.WithAnnotations(map[string]string{
			multusOptInAnnotationKey: "true",
		})
	}

	if err := strategy.Apply(ctx, cluster, targetNamespace, log); err != nil {
		log.Error(err, "failed to deploy Multus")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("failed to deploy Multus: %v", err))
		return
	}

	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
	resp.SetMessage("Multus deployed successfully")
}
