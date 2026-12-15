// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vsphere

import (
	"bytes"
	"context"
	"fmt"
	"text/template"

	"github.com/blang/semver/v4"
	"github.com/go-logr/logr"
	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/remote"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/variables"
	k8sclient "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/k8s/client"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/addons"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/config"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
	handlersutils "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/utils"
)

const (
	defaultHelmReleaseNamespace = metav1.NamespaceSystem
	defaultHelmReleaseName      = "vsphere-cpi"

	cloudSecretName     = "vsphere-cloud-secret"
	cloudConfigMapName  = "cloud-config"
	cloudConfigMapKey   = "vsphere.conf"
	credentialsUsername = "username"
	credentialsPassword = "password"
)

// CPI template input. The values template must not receive credentials.
type cpiValues struct {
	CPIVersion string
}

type cloudConfig struct {
	Global  cloudGlobal             `json:"global"  yaml:"global"`
	VCenter map[string]cloudVCenter `json:"vcenter" yaml:"vcenter"`
}

type cloudGlobal struct {
	Port            uint   `json:"port"                   yaml:"port"`
	SecretName      string `json:"secretName"             yaml:"secretName"`
	SecretNamespace string `json:"secretNamespace"        yaml:"secretNamespace"`
	Thumbprint      string `json:"thumbprint,omitempty"   yaml:"thumbprint,omitempty"`
	InsecureFlag    bool   `json:"insecureFlag,omitempty" yaml:"insecureFlag,omitempty"`
}

type cloudVCenter struct {
	Server      string   `json:"server"      yaml:"server"`
	Datacenters []string `json:"datacenters" yaml:"datacenters"`
}

type Config struct {
	*options.GlobalOptions

	kubernetesMinorVersionToCPIVersion map[string]string
	helmAddonConfig                    *addons.HelmAddonConfig
}

func NewConfig(globalOptions *options.GlobalOptions) *Config {
	return &Config{
		GlobalOptions: globalOptions,
		helmAddonConfig: addons.NewHelmAddonConfig(
			"default-vsphere-ccm-helm-values-template",
			defaultHelmReleaseNamespace,
			defaultHelmReleaseName,
		),
	}
}

func (c *Config) AddFlags(prefix string, flags *pflag.FlagSet) {
	flags.StringToStringVar(
		&c.kubernetesMinorVersionToCPIVersion,
		prefix+".cpi-versions",
		map[string]string{
			"1.33": "v1.33.1",
			"1.34": "v1.34.0",
			"1.35": "v1.35.1",
			"1.36": "v1.36.0",
			"1.37": "v1.37.0",
		},
		"map of Kubernetes minor version to vSphere CPI image tag",
	)
	c.helmAddonConfig.AddFlags(prefix+".helm-addon", flags)
}

type Provider struct {
	client              ctrlclient.Client
	helmChartInfoGetter *config.HelmChartGetter
	config              *Config
}

func New(
	c ctrlclient.Client,
	cfg *Config,
	helmChartInfoGetter *config.HelmChartGetter,
) *Provider {
	return &Provider{
		client:              c,
		config:              cfg,
		helmChartInfoGetter: helmChartInfoGetter,
	}
}

func (p *Provider) Apply(
	ctx context.Context,
	cluster *clusterv1.Cluster,
	_ *apivariables.ClusterConfigSpec,
	log logr.Logger,
) error {
	log = log.WithValues("cluster", ctrlclient.ObjectKeyFromObject(cluster))

	varMap := variables.ClusterVariablesToVariablesMap(cluster.Spec.Topology.Variables)
	vsphereSpec, err := variables.Get[v1alpha1.VSphereSpec](
		varMap,
		v1alpha1.ClusterConfigVariableName,
		v1alpha1.VSphereVariableName,
	)
	if err != nil {
		return fmt.Errorf("failed to read clusterConfig.vsphere: %w", err)
	}
	controlPlane, err := variables.Get[v1alpha1.VSphereControlPlaneNodeSpec](
		varMap,
		v1alpha1.ClusterConfigVariableName,
		"controlPlane",
		v1alpha1.VSphereVariableName,
	)
	if err != nil {
		return fmt.Errorf("failed to read clusterConfig.controlPlane.vsphere: %w", err)
	}

	// Resolve the tag before any remote write so a missing minor leaves the workload cluster untouched.
	tag, err := CPITagForVersion(cluster.Spec.Topology.Version, p.config.kubernetesMinorVersionToCPIVersion)
	if err != nil {
		return err
	}

	source, err := handlersutils.SecretForCluster(
		ctx,
		p.client,
		vsphereSpec.Credentials.SecretRef.Name,
		cluster,
	)
	if err != nil {
		return fmt.Errorf("credentials Secret %s: %w", vsphereSpec.Credentials.SecretRef.Name, err)
	}
	username, err := requiredSecretValue(source, credentialsUsername)
	if err != nil {
		return err
	}
	password, err := requiredSecretValue(source, credentialsPassword)
	if err != nil {
		return err
	}

	if err := p.ensureCloudSecret(
		ctx,
		cluster,
		cloudSecretData(vsphereSpec.Server, username, password),
	); err != nil {
		return err
	}

	conf, err := MarshalCloudConfig(vsphereSpec.Server, vsphereSpec.Thumbprint, controlPlane.MachineDetails.Datacenter)
	if err != nil {
		return err
	}
	remoteClient, err := remote.NewClusterClient(ctx, "", p.client, ctrlclient.ObjectKeyFromObject(cluster))
	if err != nil {
		return fmt.Errorf("error creating client for remote cluster: %w", err)
	}
	configMap := &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{APIVersion: corev1.SchemeGroupVersion.String(), Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      cloudConfigMapName,
			Namespace: defaultHelmReleaseNamespace,
		},
		Data: map[string]string{cloudConfigMapKey: string(conf)},
	}
	if err := k8sclient.ServerSideApply(ctx, remoteClient, configMap, k8sclient.ForceOwnership); err != nil {
		return fmt.Errorf("error creating cloud-config ConfigMap on the remote cluster: %w", err)
	}

	// Fetched after the Secret exists so a missing helm-config ConfigMap can be retried.
	helmChart, err := p.helmChartInfoGetter.For(ctx, log, config.VSphereCPI)
	if err != nil {
		return fmt.Errorf("failed to get configuration to create helm addon: %w", err)
	}

	strategy := addons.NewHelmAddonApplier(
		p.config.helmAddonConfig,
		p.client,
		helmChart,
	).WithValueTemplater(func(_ *clusterv1.Cluster, valuesTemplate string) (string, error) {
		return renderCPIValues(valuesTemplate, tag)
	})
	if err := strategy.Apply(ctx, cluster, p.config.DefaultsNamespace(), log); err != nil {
		return fmt.Errorf("failed to apply vSphere CPI addon: %w", err)
	}
	return nil
}

// ensureCloudSecret server-side applies exactly server_0, username_0, and password_0,
// then drops any other key. Apply does not remove a key owned by another field manager,
// and CPI v1.36.0 rejects unknown keys. The follow-up Update uses the Secret's resourceVersion.
func (p *Provider) ensureCloudSecret(
	ctx context.Context,
	cluster *clusterv1.Cluster,
	data map[string][]byte,
) error {
	remoteClient, err := remote.NewClusterClient(ctx, "", p.client, ctrlclient.ObjectKeyFromObject(cluster))
	if err != nil {
		return fmt.Errorf("error creating client for remote cluster: %w", err)
	}
	if err := handlersutils.EnsureNamespaceWithName(ctx, remoteClient, defaultHelmReleaseNamespace); err != nil {
		return fmt.Errorf("error creating namespace on the remote cluster: %w", err)
	}
	key := types.NamespacedName{Namespace: defaultHelmReleaseNamespace, Name: cloudSecretName}
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		return reconcileSecretData(ctx, remoteClient, key, data)
	}); err != nil {
		return fmt.Errorf("error creating Secret on the remote cluster: %w", err)
	}
	return nil
}

func reconcileSecretData(
	ctx context.Context,
	c ctrlclient.Client,
	key types.NamespacedName,
	data map[string][]byte,
) error {
	desired := &corev1.Secret{
		TypeMeta: metav1.TypeMeta{APIVersion: corev1.SchemeGroupVersion.String(), Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      key.Name,
			Namespace: key.Namespace,
		},
		Type: corev1.SecretTypeOpaque,
		Data: data,
	}
	if err := k8sclient.ServerSideApply(ctx, c, desired, k8sclient.ForceOwnership); err != nil {
		return err
	}

	current := &corev1.Secret{}
	if err := c.Get(ctx, key, current); err != nil {
		return err
	}
	if current.Type == corev1.SecretTypeOpaque && secretDataEqual(current.Data, data) {
		return nil
	}
	current.Type = corev1.SecretTypeOpaque
	current.Data = data
	return c.Update(ctx, current)
}

func secretDataEqual(current, want map[string][]byte) bool {
	if len(current) != len(want) {
		return false
	}
	for key, value := range want {
		if !bytes.Equal(current[key], value) {
			return false
		}
	}
	return true
}

func cloudSecretData(server string, username, password []byte) map[string][]byte {
	return map[string][]byte{
		"server_0":   []byte(server),
		"username_0": username,
		"password_0": password,
	}
}

func requiredSecretValue(secret *corev1.Secret, key string) ([]byte, error) {
	value := secret.Data[key]
	if len(value) == 0 {
		return nil, fmt.Errorf("credentials Secret %s key %q is missing or empty", secret.Name, key)
	}
	return value, nil
}

// CPITagForVersion selects the CPI image tag for the Cluster's Kubernetes minor.
func CPITagForVersion(kubernetesVersion string, versions map[string]string) (string, error) {
	parsed, err := semver.ParseTolerant(kubernetesVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse Kubernetes version %q: %w", kubernetesVersion, err)
	}
	minor := fmt.Sprintf("%d.%d", parsed.Major, parsed.Minor)
	tag, ok := versions[minor]
	if !ok || tag == "" {
		return "", fmt.Errorf("no vSphere CPI version configured for Kubernetes minor %s", minor)
	}
	return tag, nil
}

// MarshalCloudConfig YAML-encodes vsphere.conf. User values go through the marshaller.
func MarshalCloudConfig(server, thumbprint, datacenter string) ([]byte, error) {
	cfg := cloudConfig{
		Global: cloudGlobal{
			Port:            443,
			SecretName:      cloudSecretName,
			SecretNamespace: defaultHelmReleaseNamespace,
		},
		VCenter: map[string]cloudVCenter{
			server: {
				Server:      server,
				Datacenters: []string{datacenter},
			},
		},
	}
	if thumbprint != "" {
		cfg.Global.Thumbprint = thumbprint
	} else {
		cfg.Global.InsecureFlag = true
	}
	return yaml.Marshal(cfg)
}

func renderCPIValues(valuesTemplate, tag string) (string, error) {
	tmpl, err := template.New("vsphere-cpi").Parse(valuesTemplate)
	if err != nil {
		return "", fmt.Errorf("failed to parse vSphere CPI values template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, cpiValues{CPIVersion: tag}); err != nil {
		return "", fmt.Errorf("failed to render vSphere CPI values: %w", err)
	}
	return buf.String(), nil
}
