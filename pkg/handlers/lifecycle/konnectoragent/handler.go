// Copyright 2023 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package konnectoragent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/go-logr/logr"
	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/cluster-api/controllers/remote"
	"sigs.k8s.io/cluster-api/util/conditions"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"

	capxv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/github.com/nutanix-cloud-native/cluster-api-provider-nutanix/api/v1beta1"
	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	commonhandlers "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/lifecycle"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/addons"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/config"
	lifecycleutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/utils"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
	handlersutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/utils"
)

const (
	defaultHelmReleaseName          = "konnector-agent"
	defaultHelmReleaseNamespace     = "ntnx-system"
	defaultK8sAgentName             = "konnector-agent"
	defaultCredentialsSecretName    = defaultK8sAgentName
	defaultTrustBundleConfigMapName = "ntnx-additional-trust-bundle-konnector-agent"

	cleanupStatusCompleted  = "completed"
	cleanupStatusInProgress = "in-progress"
	cleanupStatusNotStarted = "not-started"
	cleanupStatusTimedOut   = "timed-out"

	// helmUninstallTimeout is the maximum time to wait for HelmChartProxy deletion
	// before giving up and allowing cluster deletion to proceed.
	helmUninstallTimeout = 5 * time.Minute

	// remoteCallTimeout bounds each remote workload cluster or Prism Central API call
	// during BeforeClusterDelete so unreachable endpoints do not stall the CAPI runtime
	// hook call (default 10s webhook timeout).
	remoteCallTimeout = 5 * time.Second

	// cleanupRetryAfterSeconds is the polling interval while waiting for HelmChartProxy
	// deletion to complete before allowing Cluster deletion to proceed.
	cleanupRetryAfterSeconds = 5

	// k8sClusterUUIDAnnotationKey caches the workload cluster's kube-system Namespace UID
	// on the Konnector Agent HelmChartProxy so BeforeClusterDelete can still deregister the
	// cluster from Prism Central even if the workload cluster API server becomes unreachable.
	k8sClusterUUIDAnnotationKey = v1alpha1.APIGroup + "/k8s-cluster-uuid"

	// maxClusterNameLength is the maximum cluster name length supported by Prism Central.
	maxClusterNameLength = 40
)

var errRegistrationNotFound = errors.New("cluster registration not found in Prism Central")

type Config struct {
	*options.GlobalOptions
	helmAddonConfig *addons.HelmAddonConfig
}

func NewConfig(globalOptions *options.GlobalOptions) *Config {
	return &Config{
		GlobalOptions: globalOptions,
		helmAddonConfig: addons.NewHelmAddonConfig(
			"default-konnector-agent-helm-values-template",
			defaultHelmReleaseNamespace,
			defaultHelmReleaseName,
		),
	}
}

func (c *Config) AddFlags(prefix string, flags *pflag.FlagSet) {
	c.helmAddonConfig.AddFlags(prefix+".helm-addon", flags)
}

type DefaultKonnectorAgent struct {
	client              ctrlclient.Client
	config              *Config
	helmChartInfoGetter *config.HelmChartGetter

	variableName string   // points to the global config variable
	variablePath []string // path of this variable on the global config variable
}

var (
	_ commonhandlers.Named                   = &DefaultKonnectorAgent{}
	_ lifecycle.AfterControlPlaneInitialized = &DefaultKonnectorAgent{}
	_ lifecycle.BeforeClusterUpgrade         = &DefaultKonnectorAgent{}
	_ lifecycle.BeforeClusterDelete          = &DefaultKonnectorAgent{}
)

func New(
	c ctrlclient.Client,
	cfg *Config,
	helmChartInfoGetter *config.HelmChartGetter,
) *DefaultKonnectorAgent {
	return &DefaultKonnectorAgent{
		client:              c,
		config:              cfg,
		helmChartInfoGetter: helmChartInfoGetter,
		variableName:        v1alpha1.ClusterConfigVariableName,
		variablePath:        []string{"addons", v1alpha1.KonnectorAgentVariableName},
	}
}

func (n *DefaultKonnectorAgent) Name() string {
	return "KonnectorAgentHandler"
}

func (n *DefaultKonnectorAgent) AfterControlPlaneInitialized(
	ctx context.Context,
	req *runtimehooksv1.AfterControlPlaneInitializedRequest,
	resp *runtimehooksv1.AfterControlPlaneInitializedResponse,
) {
	cluster := &req.Cluster
	commonResponse := &runtimehooksv1.CommonResponse{}
	n.apply(ctx, cluster, commonResponse)
	resp.Status = commonResponse.GetStatus()
	resp.Message = commonResponse.GetMessage()
}

func (n *DefaultKonnectorAgent) BeforeClusterUpgrade(
	ctx context.Context,
	req *runtimehooksv1.BeforeClusterUpgradeRequest,
	resp *runtimehooksv1.BeforeClusterUpgradeResponse,
) {
	cluster := &req.Cluster
	commonResponse := &runtimehooksv1.CommonResponse{}
	n.apply(ctx, cluster, commonResponse)
	resp.Status = commonResponse.GetStatus()
	resp.Message = commonResponse.GetMessage()
}

func (n *DefaultKonnectorAgent) apply(
	ctx context.Context,
	cluster *clusterv1.Cluster,
	resp *runtimehooksv1.CommonResponse,
) {
	clusterKey := ctrlclient.ObjectKeyFromObject(cluster)

	log := ctrl.LoggerFrom(ctx).WithValues(
		"cluster",
		clusterKey,
	)

	varMap := variables.ClusterVariablesToVariablesMap(cluster.Spec.Topology.Variables)
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
	k8sAgentVar, err := variables.Get[apivariables.NutanixKonnectorAgent](
		varMap,
		n.variableName,
		n.variablePath...,
	)
	if err != nil {
		if variables.IsNotFoundError(err) {
			log.
				Info(
					"Skipping Konnector Agent handler," +
						"cluster does not specify request Konnector Agent addon deployment",
				)
			return
		}
		log.Error(
			err,
			"failed to read Konnector Agent variable from cluster definition",
		)
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(
			fmt.Sprintf("failed to read Konnector Agent variable from cluster definition: %v",
				err,
			),
		)
		return
	}

	// Ensure pc credentials are provided
	if k8sAgentVar.Credentials == nil {
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage("name of the Secret containing PC credentials must be set")
		return
	}

	// It's possible to have the credentials Secret be created by the Helm chart.
	// However, that would leave the credentials visible in the HelmChartProxy.
	// Instead, we'll create the Secret on the remote cluster and reference it in the Helm values.
	err = handlersutils.EnsureClusterOwnerReferenceForObject(
		ctx,
		n.client,
		corev1.TypedLocalObjectReference{
			Kind: "Secret",
			Name: k8sAgentVar.Credentials.SecretRef.Name,
		},
		cluster,
	)
	if err != nil {
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(
			fmt.Sprintf("error updating owner references on Nutanix k8s agent source Secret: %v",
				err,
			),
		)
		return
	}
	key := ctrlclient.ObjectKey{
		Name:      defaultCredentialsSecretName,
		Namespace: defaultHelmReleaseNamespace,
	}
	err = handlersutils.CopySecretToRemoteCluster(
		ctx,
		n.client,
		k8sAgentVar.Credentials.SecretRef.Name,
		key,
		cluster,
	)
	if err != nil {
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(
			fmt.Sprintf("error creating Nutanix k8s agent Credentials Secret on the remote cluster: %v",
				err,
			),
		)
		return
	}

	// The Konnector Agent runs as a privileged workload (it reads kube-system
	// UUID, manages kubeconfigs, etc.) and is rejected by baseline / restricted
	// Pod Security Admission. Label its namespace so PSA does not block it.
	remoteClient, err := remote.NewClusterClient(
		ctx,
		"",
		n.client,
		ctrlclient.ObjectKeyFromObject(cluster),
	)
	if err != nil {
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("error creating remote cluster client: %v", err))
		return
	}
	if err := handlersutils.EnsureNamespaceWithMetadata(
		ctx,
		remoteClient,
		defaultHelmReleaseNamespace,
		handlersutils.PrivilegedPodSecurityEnforceLabels,
		nil,
	); err != nil {
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf(
			"failed to ensure %q namespace on the remote cluster: %v",
			defaultHelmReleaseNamespace, err,
		))
		return
	}

	kubeSystemNS := &corev1.Namespace{}
	if err := remoteClient.Get(
		ctx,
		types.NamespacedName{Name: metav1.NamespaceSystem},
		kubeSystemNS,
	); err != nil {
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf(
			"failed to get %q namespace from the remote cluster: %v",
			metav1.NamespaceSystem, err,
		))
		return
	}

	var strategy addons.Applier
	helmChart, err := n.helmChartInfoGetter.For(ctx, log, config.KonnectorAgent)
	if err != nil {
		log.Error(
			err,
			"failed to get configmap with helm settings",
		)
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(
			fmt.Sprintf("failed to get configuration to create helm addon: %v",
				err,
			),
		)
		return
	}
	clusterConfigVar, err := variables.Get[apivariables.ClusterConfigSpec](
		varMap,
		v1alpha1.ClusterConfigVariableName,
	)
	if err != nil {
		log.Error(
			err,
			"failed to read clusterConfig variable from cluster definition",
		)
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(
			fmt.Sprintf("failed to read clusterConfig variable from cluster definition: %v",
				err,
			),
		)
		return
	}
	helmApplier := addons.NewHelmAddonApplier(
		n.config.helmAddonConfig,
		n.client,
		helmChart,
	).WithValueTemplater(templateValuesFunc(clusterConfigVar.Nutanix, cluster, k8sAgentVar))
	if kubeSystemNS.UID != "" {
		helmApplier = helmApplier.WithAnnotations(map[string]string{
			k8sClusterUUIDAnnotationKey: string(kubeSystemNS.UID),
		})
	}
	strategy = helmApplier

	if err := strategy.Apply(ctx, cluster, n.config.DefaultsNamespace(), log); err != nil {
		log.Error(err, "Helm strategy Apply failed")
		err = fmt.Errorf("failed to apply Konnector Agent addon: %w", err)
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(err.Error())
		return
	}
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func templateValuesFunc(
	nutanixConfig *v1alpha1.NutanixSpec,
	cluster *clusterv1.Cluster,
	k8sAgentVar apivariables.NutanixKonnectorAgent,
) func(*clusterv1.Cluster, string) (string, error) {
	return func(_ *clusterv1.Cluster, valuesTemplate string) (string, error) {
		joinQuoted := template.FuncMap{
			"joinQuoted": func(items []string) string {
				for i, item := range items {
					items[i] = fmt.Sprintf("%q", item)
				}
				return strings.Join(items, ", ")
			},
		}
		helmValuesTemplate, err := template.New("").Funcs(joinQuoted).Parse(valuesTemplate)
		if err != nil {
			return "", fmt.Errorf("failed to parse Helm values template: %w", err)
		}

		type input struct {
			AgentName                            string
			PrismCentralHost                     string
			PrismCentralPort                     uint16
			PrismCentralInsecure                 bool
			PrismCentralAdditionalTrustBundle    string
			CreateAdditionalTrustBundleConfigMap bool
			AdditionalTrustBundleConfigMapName   string
			ClusterName                          string
			CategoryMappings                     string
			PrismCredentialsSecretName           string
			EnableKubeconfigUpload               bool
			ControlPlaneEndpoint                 string
		}

		address, port, err := nutanixConfig.PrismCentralEndpoint.ParseURL()
		if err != nil {
			return "", err
		}

		// Prism Central has a limit on cluster name length
		// Truncate the cluster name if it exceeds this limit
		clusterName := truncatedClusterName(cluster.Name)

		// Extract categoryMappings from worker config additionalCategories
		categoryMappings := extractCategoryMappings(cluster)

		// Default EnableKubeconfigUpload to true when not explicitly set.
		enableKubeconfigUpload := true
		if k8sAgentVar.EnableKubeconfigUpload != nil {
			enableKubeconfigUpload = *k8sAgentVar.EnableKubeconfigUpload
		}

		// Derive the control plane endpoint from the Cluster object.
		var controlPlaneEndpoint string
		cpHost := cluster.Spec.ControlPlaneEndpoint.Host
		cpPort := cluster.Spec.ControlPlaneEndpoint.Port
		if cpHost != "" && cpPort > 0 {
			controlPlaneEndpoint = fmt.Sprintf("https://%s:%d", cpHost, cpPort)
		}

		// Determine if we should use insecure connection to Prism Central.
		// If insecure is false but no trust bundle is provided, fall back to insecure mode
		// to maintain backward compatibility and avoid connection failures.
		prismCentralInsecure := nutanixConfig.PrismCentralEndpoint.Insecure
		hasTrustBundle := nutanixConfig.PrismCentralEndpoint.AdditionalTrustBundle != ""

		if !prismCentralInsecure && !hasTrustBundle {
			// Fallback: insecure=false but no trust bundle -> use insecure mode
			prismCentralInsecure = true
		}

		// Handle additional trust bundle for Prism Central.
		// Only configure trust bundle if insecure is false and trust bundle is provided.
		var additionalTrustBundle string
		createTrustBundleConfigMap := false
		trustBundleConfigMapName := ""

		if !prismCentralInsecure && hasTrustBundle {
			additionalTrustBundle = nutanixConfig.PrismCentralEndpoint.AdditionalTrustBundle
			createTrustBundleConfigMap = true
			trustBundleConfigMapName = defaultTrustBundleConfigMapName
		}

		templateInput := input{
			AgentName:                            defaultK8sAgentName,
			PrismCentralHost:                     address,
			PrismCentralPort:                     port,
			PrismCentralInsecure:                 prismCentralInsecure,
			PrismCentralAdditionalTrustBundle:    additionalTrustBundle,
			CreateAdditionalTrustBundleConfigMap: createTrustBundleConfigMap,
			AdditionalTrustBundleConfigMapName:   trustBundleConfigMapName,
			ClusterName:                          clusterName,
			CategoryMappings:                     categoryMappings,
			PrismCredentialsSecretName:           defaultCredentialsSecretName,
			EnableKubeconfigUpload:               enableKubeconfigUpload,
			ControlPlaneEndpoint:                 controlPlaneEndpoint,
		}

		var b bytes.Buffer
		err = helmValuesTemplate.Execute(&b, templateInput)
		if err != nil {
			return "", fmt.Errorf("failed setting PrismCentral configuration in template: %w", err)
		}

		return b.String(), nil
	}
}

// extractCategoryMappings extracts additionalCategories from both control plane and worker config variables
// and converts them to comma-separated format.
func extractCategoryMappings(cluster *clusterv1.Cluster) string {
	var categories []string

	// Extract control plane nodes categories from cluster topology variables
	if cluster.Spec.Topology.IsDefined() && cluster.Spec.Topology.Variables != nil {
		varMap := variables.ClusterVariablesToVariablesMap(cluster.Spec.Topology.Variables)
		categories = append(categories, extractCategoriesFromVarMap(varMap)...)
	}

	// Append machine deployment overrides from all machine deployments
	if cluster.Spec.Topology.IsDefined() && len(cluster.Spec.Topology.Workers.MachineDeployments) > 0 {
		for i := range cluster.Spec.Topology.Workers.MachineDeployments {
			md := &cluster.Spec.Topology.Workers.MachineDeployments[i]
			if len(md.Variables.Overrides) > 0 {
				mdVarMap := variables.ClusterVariablesToVariablesMap(md.Variables.Overrides)
				mdCategories := extractCategoriesFromVarMap(mdVarMap)
				if len(mdCategories) > 0 {
					categories = append(categories, mdCategories...)
				}
			}
		}
	}

	if len(categories) == 0 {
		return ""
	}

	// Remove duplicate category pairs (same key=value pairs)
	categories = removeDuplicateCategories(categories)

	return strings.Join(categories, ",")
}

// extractCategoriesFromVarMap extracts additionalCategories from a variable map
// and returns them as a slice of "key=value" strings. It extracts from both control plane and worker config.
func extractCategoriesFromVarMap(varMap map[string]apiextensionsv1.JSON) []string {
	var categories []string

	clusterConfigVar, err := variables.Get[apivariables.ClusterConfigSpec](
		varMap,
		v1alpha1.ClusterConfigVariableName,
	)
	if err == nil && clusterConfigVar.ControlPlane != nil &&
		clusterConfigVar.ControlPlane.Nutanix != nil &&
		clusterConfigVar.ControlPlane.Nutanix.MachineDetails.AdditionalCategories != nil &&
		len(clusterConfigVar.ControlPlane.Nutanix.MachineDetails.AdditionalCategories) > 0 {
		categories = append(
			categories,
			formatCategoriesFromSlice(clusterConfigVar.ControlPlane.Nutanix.MachineDetails.AdditionalCategories)...,
		)
	}

	// Then, extract worker categories
	workerConfigVar, err := variables.Get[apivariables.WorkerNodeConfigSpec](
		varMap,
		v1alpha1.WorkerConfigVariableName,
	)
	if err == nil && workerConfigVar.Nutanix != nil &&
		workerConfigVar.Nutanix.MachineDetails.AdditionalCategories != nil &&
		len(workerConfigVar.Nutanix.MachineDetails.AdditionalCategories) > 0 {
		categories = append(
			categories,
			formatCategoriesFromSlice(workerConfigVar.Nutanix.MachineDetails.AdditionalCategories)...,
		)
	}
	return categories
}

// formatCategoriesFromSlice formats a slice of NutanixCategoryIdentifier into "key=value" strings.
// It filters out categories with empty keys or values.
func formatCategoriesFromSlice(categories []capxv1.NutanixCategoryIdentifier) []string {
	var result []string
	for _, cat := range categories {
		if cat.Key != "" && cat.Value != "" {
			categoryValue := fmt.Sprintf("%s=%s", cat.Key, cat.Value)
			result = append(result, categoryValue)
		}
	}
	return result
}

// removeDuplicateCategories removes duplicate category pairs (same key=value pairs)
// while preserving the order of first occurrence.
func removeDuplicateCategories(categories []string) []string {
	seen := make(map[string]bool)
	result := make([]string, 0, len(categories))

	for _, cat := range categories {
		if !seen[cat] {
			seen[cat] = true
			result = append(result, cat)
		}
	}

	return result
}

func truncatedClusterName(name string) string {
	if len(name) > maxClusterNameLength {
		return name[:maxClusterNameLength]
	}
	return name
}

func (n *DefaultKonnectorAgent) BeforeClusterDelete(
	ctx context.Context,
	req *runtimehooksv1.BeforeClusterDeleteRequest,
	resp *runtimehooksv1.BeforeClusterDeleteResponse,
) {
	cluster := &req.Cluster
	clusterKey := ctrlclient.ObjectKeyFromObject(cluster)

	log := ctrl.LoggerFrom(ctx).WithValues(
		"cluster",
		clusterKey,
	)

	if !cluster.Spec.Topology.IsDefined() {
		log.Info(
			"Skipping Konnector Agent cleanup, cluster has no topology",
		)
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		return
	}
	varMap := variables.ClusterVariablesToVariablesMap(cluster.Spec.Topology.Variables)
	_, err := variables.Get[apivariables.NutanixKonnectorAgent](
		varMap,
		n.variableName,
		n.variablePath...,
	)
	if err != nil {
		if variables.IsNotFoundError(err) {
			log.Info(
				"Skipping Konnector Agent cleanup, addon not specified in cluster definition",
			)
			resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
			return
		}
		log.Error(
			err,
			"failed to read Konnector Agent variable from cluster definition",
		)
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(
			fmt.Sprintf("failed to read Konnector Agent variable from cluster definition: %v",
				err,
			),
		)
		return
	}

	// CAPI 1.12+ strips cluster status from the hook request. Fetch the full Cluster from the API
	// so we have phase and conditions for the cleanup skip logic.
	clusterWithStatus := &clusterv1.Cluster{}
	if err := n.client.Get(ctx, clusterKey, clusterWithStatus); err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("Cluster not found (may already be deleted), allowing deletion")
			resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
			return
		}
		log.Error(err, "Failed to get cluster with status for cleanup decision, will retry")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("failed to get cluster with status: %v", err))
		return
	}

	// Skip when cluster phase means we should not call the workload API or run cleanup.
	// - Pending/Provisioning: Kubernetes API has not been created / user could not create resources.
	// We intentionally do NOT skip when phase is Deleting: we must wait until Konnector Agent
	// completes unregistration of the cluster in Prism Central. If we skipped on Deleting, we would
	// allow cluster deletion before cleanup finishes. We rely on checkCleanupStatus to handle
	// in-progress and completed states of HelmChartProxy deletion, so we should not include
	// ClusterPhaseDeleting here.
	phase := clusterWithStatus.Status.GetTypedPhase()
	log.Info("Cluster phase in konnector agent before cluster delete", "phase", phase)
	if phase == clusterv1.ClusterPhasePending ||
		phase == clusterv1.ClusterPhaseProvisioning {
		log.Info("Skipping Konnector Agent cleanup based on cluster phase", "phase", phase)
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		return
	}

	// Skip workload cluster API call when control plane was never initialized (e.g. misconfigured
	// cluster, control plane endpoint in use). Avoid calling the
	// workload API when the cluster is not reachable.
	if !conditions.IsTrue(clusterWithStatus, clusterv1.ClusterControlPlaneInitializedCondition) {
		log.Info("Control plane not initialized, skipping Konnector Agent cleanup and allowing deletion")
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		return
	}

	// Check local HelmChartProxy cleanup state before making any remote workload cluster
	// or Prism Central API calls. Once HelmChartProxy is deleted (or has exceeded the
	// uninstall timeout), we should not stall on potentially unreachable remote endpoints.
	cleanupStatus, statusMsg, cachedClusterUUID, err := n.checkCleanupStatus(ctx, clusterWithStatus, log)
	if err != nil {
		log.Error(err, "Failed to check cleanup status")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(err.Error())
		return
	}

	switch cleanupStatus {
	case cleanupStatusCompleted:
		log.Info("Konnector Agent cleanup already completed")
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		return
	case cleanupStatusTimedOut:
		log.Error(
			fmt.Errorf("konnector Agent helm uninstallation timed out after %v", helmUninstallTimeout),
			"Konnector Agent cleanup timed out; forcing Prism Central deregistration and allowing cluster deletion",
			"details", statusMsg,
		)
		if forceErr := forceDeleteClusterRegistrationInPC(
			ctx,
			n.client,
			clusterWithStatus,
			cachedClusterUUID,
			log,
		); forceErr != nil {
			log.Error(
				forceErr,
				"Best-effort forced Prism Central cluster deregistration failed, allowing cluster deletion to proceed",
			)
		}
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		return
	}

	// Check cluster is registered in PC. If the agent already unregistered the cluster
	// (or PC/workload API is unreachable), allow cluster deletion to proceed without waiting.
	clusterRegistered, err := isClusterRegisteredInPC(ctx, n.client, clusterWithStatus, cachedClusterUUID, log)
	if err != nil {
		log.Error(err, "Failed to check if cluster is registered in Prism Central, continuing with deletion anyway")
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		return
	}
	if !clusterRegistered {
		log.Info("Cluster is not registered in Prism Central, skipping cleanup")
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		return
	}

	switch cleanupStatus {
	case cleanupStatusInProgress:
		log.Info("Konnector Agent cleanup in progress, requesting retry", "details", statusMsg)
		resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		resp.SetRetryAfterSeconds(cleanupRetryAfterSeconds)
		resp.SetMessage(fmt.Sprintf(
			"Konnector Agent cleanup in progress. Waiting for HelmChartProxy deletion to complete. %s",
			statusMsg,
		))
		return
	case cleanupStatusNotStarted:
		log.Info("Starting Konnector Agent cleanup")
	}

	err = n.deleteHelmChartProxy(ctx, clusterWithStatus, log)
	if err != nil {
		log.Error(err, "Failed to delete HelmChartProxy")
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(fmt.Sprintf("Failed to delete Konnector Agent HelmChartProxy: %v", err))
		return
	}

	// Return ResponseStatusSuccess with RetryAfterSeconds so CAPI treats the hook as
	// blocking (not failed) and re-polls after cleanupRetryAfterSeconds.
	log.Info("Konnector Agent cleanup initiated, will monitor progress")
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
	resp.SetRetryAfterSeconds(cleanupRetryAfterSeconds)
	resp.SetMessage("Konnector Agent cleanup initiated. Waiting for HelmChartProxy deletion to start.")
}

func (n *DefaultKonnectorAgent) deleteHelmChartProxy(
	ctx context.Context,
	cluster *clusterv1.Cluster,
	log logr.Logger,
) error {
	clusterUUID, ok := cluster.Annotations[v1alpha1.ClusterUUIDAnnotationKey]
	if !ok {
		return fmt.Errorf(
			"cluster UUID not found in cluster annotations - missing key %s",
			v1alpha1.ClusterUUIDAnnotationKey,
		)
	}

	// Create HelmChartProxy with the same naming pattern used during creation
	hcp := &caaphv1.HelmChartProxy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("%s-%s", defaultHelmReleaseName, clusterUUID),
			Namespace: cluster.Namespace,
		},
	}

	// First, try to gracefully trigger helm uninstall while cluster is still accessible
	log.Info("Initiating graceful deletion of Konnector Agent", "name", hcp.Name, "namespace", hcp.Namespace)

	// Get the current HCP to check if it exists and get its current state
	currentHCP := &caaphv1.HelmChartProxy{}
	err := n.client.Get(ctx, ctrlclient.ObjectKeyFromObject(hcp), currentHCP)
	if err != nil {
		if ctrlclient.IgnoreNotFound(err) == nil {
			log.Info("Konnector Agent HelmChartProxy is not present on cluster", "name", hcp.Name)
			return nil
		}
		return fmt.Errorf("failed to get HelmChartProxy %q: %w", ctrlclient.ObjectKeyFromObject(hcp), err)
	}

	// Now delete the HelmChartProxy - CAAPH will handle the helm uninstall
	log.Info("Deleting Konnector Agent HelmChartProxy", "name", hcp.Name, "namespace", hcp.Namespace)
	if err := n.client.Delete(ctx, currentHCP); err != nil {
		if ctrlclient.IgnoreNotFound(err) == nil {
			log.Info("Konnector Agent HelmChartProxy already deleted", "name", hcp.Name)
			return nil
		}
		return fmt.Errorf(
			"failed to delete Konnector Agent HelmChartProxy %q: %w",
			ctrlclient.ObjectKeyFromObject(hcp),
			err,
		)
	}

	return nil
}

// checkCleanupStatus checks the current status of Konnector Agent cleanup.
// Returns: status ("completed", "in-progress", "not-started", or "timed-out"), status message,
// cached workload kube-system UID annotation (if present), and error.
func (n *DefaultKonnectorAgent) checkCleanupStatus(
	ctx context.Context,
	cluster *clusterv1.Cluster,
	log logr.Logger,
) (status, statusMsg, cachedClusterUUID string, err error) {
	clusterUUID, ok := cluster.Annotations[v1alpha1.ClusterUUIDAnnotationKey]
	if !ok {
		return cleanupStatusCompleted, "No cluster UUID found, assuming no agent installed", "", nil
	}

	// Check if HelmChartProxy exists
	hcp := &caaphv1.HelmChartProxy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("%s-%s", defaultHelmReleaseName, clusterUUID),
			Namespace: cluster.Namespace,
		},
	}

	err = n.client.Get(ctx, ctrlclient.ObjectKeyFromObject(hcp), hcp)
	if err != nil {
		if apierrors.IsNotFound(err) {
			log.Info("HelmChartProxy not found, cleanup completed", "name", hcp.Name)
			return cleanupStatusCompleted, "HelmChartProxy successfully deleted", "", nil
		}
		return "", "", "", fmt.Errorf("failed to get HelmChartProxy %q: %w", ctrlclient.ObjectKeyFromObject(hcp), err)
	}

	cachedClusterUUID = hcp.Annotations[k8sClusterUUIDAnnotationKey]

	// HCP exists - check if it's being deleted
	if hcp.DeletionTimestamp != nil {
		// Check if deletion has timed out
		deletionDuration := time.Since(hcp.DeletionTimestamp.Time)
		if deletionDuration > helmUninstallTimeout {
			statusMsg := fmt.Sprintf(
				"HelmChartProxy %q has been in deletion state for %v (timeout: %v). "+
					"Possible causes: stuck finalizers, helm uninstall failure, or workload cluster unreachable. "+
					"HelmChartProxy status: %+v",
				ctrlclient.ObjectKeyFromObject(hcp),
				deletionDuration,
				helmUninstallTimeout,
				hcp.Status,
			)
			log.Error(
				fmt.Errorf("helm uninstall timeout exceeded"),
				"HelmChartProxy deletion timed out",
				"name", hcp.Name,
				"deletionTimestamp", hcp.DeletionTimestamp.Time,
				"duration", deletionDuration,
				"timeout", helmUninstallTimeout,
				"finalizers", hcp.Finalizers,
				"status", hcp.Status,
			)
			return cleanupStatusTimedOut, statusMsg, cachedClusterUUID, nil
		}

		statusMsg := fmt.Sprintf(
			"HelmChartProxy is being deleted (in progress for %v, timeout in %v)",
			deletionDuration,
			helmUninstallTimeout-deletionDuration,
		)
		log.Info("HelmChartProxy is being deleted, cleanup in progress",
			"name", hcp.Name,
			"deletionDuration", deletionDuration,
			"remainingTime", helmUninstallTimeout-deletionDuration,
		)
		return cleanupStatusInProgress, statusMsg, cachedClusterUUID, nil
	}

	// HCP exists and is not being deleted
	log.Info("HelmChartProxy exists, cleanup not started", "name", hcp.Name)
	return cleanupStatusNotStarted, "HelmChartProxy exists and needs to be deleted", cachedClusterUUID, nil
}

func newPrismCentralKonnectorClientForCluster(
	ctx context.Context,
	client ctrlclient.Client,
	cluster *clusterv1.Cluster,
) (*lifecycleutils.PrismCentralKonnectorClient, error) {
	varMap := variables.ClusterVariablesToVariablesMap(cluster.Spec.Topology.Variables)
	clusterConfigVar, err := variables.Get[apivariables.ClusterConfigSpec](
		varMap,
		v1alpha1.ClusterConfigVariableName,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to read clusterConfig variable: %w", err)
	}

	if clusterConfigVar.Nutanix == nil || clusterConfigVar.Nutanix.PrismCentralEndpoint.URL == "" {
		return nil, fmt.Errorf("prism central endpoint not configured")
	}

	prismCentralEndpointSpec := clusterConfigVar.Nutanix.PrismCentralEndpoint
	host, port, err := prismCentralEndpointSpec.ParseURL()
	if err != nil {
		return nil, fmt.Errorf("failed to parse prism central endpoint URL: %w", err)
	}

	k8sAgentVar, err := variables.Get[apivariables.NutanixKonnectorAgent](
		varMap,
		v1alpha1.ClusterConfigVariableName,
		"addons", v1alpha1.KonnectorAgentVariableName,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to read konnector agent variable: %w", err)
	}

	if k8sAgentVar.Credentials == nil || k8sAgentVar.Credentials.SecretRef.Name == "" {
		return nil, fmt.Errorf("konnector agent credentials secret not configured")
	}

	credentialsSecret := &corev1.Secret{}
	err = client.Get(ctx, types.NamespacedName{
		Namespace: cluster.Namespace,
		Name:      k8sAgentVar.Credentials.SecretRef.Name,
	}, credentialsSecret)
	if err != nil {
		return nil, fmt.Errorf("failed to get credentials secret: %w", err)
	}

	usernameData, ok := credentialsSecret.Data["username"]
	if !ok {
		return nil, fmt.Errorf("credentials secret does not contain 'username' key")
	}
	passwordData, ok := credentialsSecret.Data["password"]
	if !ok {
		return nil, fmt.Errorf("credentials secret does not contain 'password' key")
	}

	credentials := prismgoclient.Credentials{
		Endpoint: fmt.Sprintf("%s:%d", host, port),
		URL:      fmt.Sprintf("https://%s:%d", host, port),
		Username: string(usernameData),
		Password: string(passwordData),
		Insecure: prismCentralEndpointSpec.Insecure,
		Port:     fmt.Sprintf("%d", port),
	}

	var trustBundle string
	if !prismCentralEndpointSpec.Insecure {
		trustBundle = prismCentralEndpointSpec.AdditionalTrustBundle
	}

	pcClient, err := lifecycleutils.NewPrismCentralKonnectorClient(&credentials, trustBundle)
	if err != nil {
		return nil, fmt.Errorf("failed to create prism central konnector client: %w", err)
	}

	return pcClient, nil
}

// resolveClusterRegistrationUUID resolves the workload cluster's Prism Central registration UUID
// (its kube-system Namespace UID) using:
//  1. The cached annotation on the Konnector Agent HelmChartProxy, if present.
//  2. The workload cluster's kube-system Namespace UID via a bounded remote client call.
//  3. Prism Central's GetK8sRegistrationList API matching the truncated 40-char cluster name,
//     for clusters created before the annotation existed whose workload API is unreachable.
func resolveClusterRegistrationUUID(
	ctx context.Context,
	client ctrlclient.Client,
	pcClient *lifecycleutils.PrismCentralKonnectorClient,
	cluster *clusterv1.Cluster,
	cachedClusterUUID string,
	log logr.Logger,
) (string, error) {
	if cachedClusterUUID != "" {
		return cachedClusterUUID, nil
	}

	kubeCtx, kubeCancel := context.WithTimeout(ctx, remoteCallTimeout)
	defer kubeCancel()

	var kubeErr error
	remoteClient, err := remote.NewClusterClient(kubeCtx, "", client, ctrlclient.ObjectKeyFromObject(cluster))
	if err != nil {
		kubeErr = fmt.Errorf("failed to create remote cluster client: %w", err)
	} else {
		kubeSystemNS := &corev1.Namespace{}
		if getErr := remoteClient.Get(
			kubeCtx,
			types.NamespacedName{Name: metav1.NamespaceSystem},
			kubeSystemNS,
		); getErr != nil {
			kubeErr = fmt.Errorf("failed to get kube-system namespace from cluster(%s): %w", cluster.Name, getErr)
		} else if kubeSystemNS.UID != "" {
			return string(kubeSystemNS.UID), nil
		} else {
			kubeErr = fmt.Errorf("kube-system namespace on cluster(%s) has empty UID", cluster.Name)
		}
	}

	log.Info(
		"Workload cluster kube-system UID unavailable, falling back to Prism Central registration list",
		"reason", kubeErr.Error(),
	)

	listCtx, listCancel := context.WithTimeout(ctx, remoteCallTimeout)
	defer listCancel()

	registrations, listErr := pcClient.ListClusterRegistrations(listCtx)
	if listErr != nil {
		return "", fmt.Errorf(
			"failed to resolve cluster UUID from workload cluster (%w) and Prism Central registration list (%w)",
			kubeErr,
			listErr,
		)
	}

	expectedName := truncatedClusterName(cluster.Name)
	var matchedUUIDs []string
	for _, reg := range registrations {
		if reg != nil && reg.Name != nil && *reg.Name == expectedName && reg.UUID != "" {
			matchedUUIDs = append(matchedUUIDs, reg.UUID)
		}
	}

	switch len(matchedUUIDs) {
	case 0:
		return "", errRegistrationNotFound
	case 1:
		return matchedUUIDs[0], nil
	default:
		return "", fmt.Errorf(
			"ambiguous Prism Central cluster registration lookup for name %q: matched %d registrations",
			expectedName,
			len(matchedUUIDs),
		)
	}
}

// isClusterRegisteredInPC checks if the cluster is registered in Prism Central by calling
// the Konnector GetClusterRegistration API using the cluster's kube-system namespace UUID.
func isClusterRegisteredInPC(
	ctx context.Context,
	client ctrlclient.Client,
	cluster *clusterv1.Cluster,
	cachedClusterUUID string,
	log logr.Logger,
) (bool, error) {
	pcClient, err := newPrismCentralKonnectorClientForCluster(ctx, client, cluster)
	if err != nil {
		return false, err
	}

	clusterUUID, err := resolveClusterRegistrationUUID(ctx, client, pcClient, cluster, cachedClusterUUID, log)
	if err != nil {
		if errors.Is(err, errRegistrationNotFound) {
			return false, nil
		}
		return false, err
	}

	getCtx, getCancel := context.WithTimeout(ctx, remoteCallTimeout)
	defer getCancel()

	_, err = pcClient.GetClusterRegistration(getCtx, clusterUUID)
	if err != nil {
		return false, fmt.Errorf("failed to get cluster(%s) registration: %w", clusterUUID, err)
	}

	log.Info("Cluster is registered in Prism Central", "clusterUUID", clusterUUID)
	return true, nil
}

// forceDeleteClusterRegistrationInPC performs best-effort forced cleanup of the cluster's
// kubeconfig and registration in Prism Central when HelmChartProxy uninstall times out.
func forceDeleteClusterRegistrationInPC(
	ctx context.Context,
	client ctrlclient.Client,
	cluster *clusterv1.Cluster,
	cachedClusterUUID string,
	log logr.Logger,
) error {
	pcClient, err := newPrismCentralKonnectorClientForCluster(ctx, client, cluster)
	if err != nil {
		return err
	}

	clusterUUID, err := resolveClusterRegistrationUUID(ctx, client, pcClient, cluster, cachedClusterUUID, log)
	if err != nil {
		if errors.Is(err, errRegistrationNotFound) {
			log.Info("Cluster registration already absent in Prism Central")
			return nil
		}
		return err
	}

	kcCtx, kcCancel := context.WithTimeout(ctx, remoteCallTimeout)
	defer kcCancel()

	if kcErr := pcClient.DeleteClusterRegistrationKubeconfig(kcCtx, clusterUUID, true); kcErr != nil {
		log.Info(
			"Best-effort deletion of cluster kubeconfig in Prism Central returned error (continuing with registration deletion)",
			"clusterUUID",
			clusterUUID,
			"error",
			kcErr.Error(),
		)
	}

	delCtx, delCancel := context.WithTimeout(ctx, remoteCallTimeout)
	defer delCancel()

	if err := pcClient.DeleteClusterRegistration(delCtx, clusterUUID, true); err != nil {
		return fmt.Errorf("failed to force delete cluster(%s) registration in Prism Central: %w", clusterUUID, err)
	}

	log.Info("Forced Prism Central cluster deregistration initiated", "clusterUUID", clusterUUID)
	return nil
}
