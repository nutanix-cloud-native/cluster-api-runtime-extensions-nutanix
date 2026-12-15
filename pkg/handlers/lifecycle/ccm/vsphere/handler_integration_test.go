// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vsphere

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/remote"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/config"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/options"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/test/helpers"
)

func TestVSphereCPIApply(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "vSphere CPI apply suite")
}

var _ = Describe("vSphere CPI Apply", func() {
	var (
		ctx    = context.Background()
		scheme = runtime.NewScheme()
		c      ctrlclient.Client
		cfg    *Config
	)

	BeforeEach(func() {
		utilruntime.Must(clientgoscheme.AddToScheme(scheme))
		utilruntime.Must(clusterv1.AddToScheme(scheme))
		utilruntime.Must(caaphv1.AddToScheme(scheme))
		var err error
		c, err = helpers.TestEnv.GetK8sClientWithScheme(scheme)
		Expect(err).NotTo(HaveOccurred())

		opts := options.NewGlobalOptions()
		fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
		opts.AddFlags(fs)
		Expect(fs.Parse([]string{"--helm-addons-configmap=vsphere-helm-config"})).To(Succeed())
		cfg = NewConfig(opts)
		cpiFlags := pflag.NewFlagSet("cpi", pflag.ContinueOnError)
		cfg.AddFlags("ccm.vsphere", cpiFlags)
		Expect(cpiFlags.Parse(nil)).To(Succeed())
	})

	It("writes the Secret before a missing helm-config ConfigMap, then converges", func() {
		cluster := createCPICluster(ctx, c, "v1.35.3", "creds")
		Expect(helpers.TestEnv.WithFakeRemoteClusterClient(cluster)).To(Succeed())
		createCredentials(ctx, c, cluster, "creds", "smoke-user", "smoke-pass")
		createValuesTemplate(ctx, c)

		provider := New(c, cfg, config.NewHelmChartGetterFromConfigMap(
			cfg.HelmAddonsConfigMapName(), cfg.DefaultsNamespace(), c,
		))
		err := provider.Apply(ctx, cluster, nil, logr.Discard())
		Expect(err).To(HaveOccurred())

		remoteClient := remoteClientFor(ctx, c, cluster)
		secret := &corev1.Secret{}
		Expect(
			remoteClient.Get(ctx, ctrlclient.ObjectKey{Namespace: "kube-system", Name: cloudSecretName}, secret),
		).To(Succeed())
		Expect(secret.Data).To(Equal(map[string][]byte{
			"server_0":   []byte("vcenter.example.com"),
			"username_0": []byte("smoke-user"),
			"password_0": []byte("smoke-pass"),
		}))

		createHelmConfig(ctx, c, cfg)
		Expect(provider.Apply(ctx, cluster, nil, logr.Discard())).To(Succeed())
		Expect(provider.Apply(ctx, cluster, nil, logr.Discard())).To(Succeed())

		configMap := &corev1.ConfigMap{}
		Expect(
			remoteClient.Get(ctx, ctrlclient.ObjectKey{Namespace: "kube-system", Name: cloudConfigMapName}, configMap),
		).To(Succeed())
		Expect(configMap.Data).To(HaveKey(cloudConfigMapKey))

		proxies := &caaphv1.HelmChartProxyList{}
		Expect(c.List(ctx, proxies, ctrlclient.InNamespace(cluster.Namespace))).To(Succeed())
		Expect(proxies.Items).To(HaveLen(1))
		Expect(proxies.Items[0].Spec.ReleaseName).To(Equal("vsphere-cpi"))
		Expect(proxies.Items[0].Spec.ValuesTemplate).To(ContainSubstring("daemonset"))
		Expect(proxies.Items[0].Spec.ValuesTemplate).To(ContainSubstring("v1.35.1"))
		Expect(proxies.Items[0].Spec.ValuesTemplate).NotTo(ContainSubstring("smoke-user"))
		Expect(proxies.Items[0].Spec.ValuesTemplate).NotTo(ContainSubstring("smoke-pass"))
	})

	It("does not write a remote Secret when a credential key is empty", func() {
		cluster := createCPICluster(ctx, c, "v1.35.3", "empty-creds")
		Expect(helpers.TestEnv.WithFakeRemoteClusterClient(cluster)).To(Succeed())
		createCredentials(ctx, c, cluster, "empty-creds", "smoke-user", "")

		provider := New(c, cfg, config.NewHelmChartGetterFromConfigMap(
			cfg.HelmAddonsConfigMapName(), cfg.DefaultsNamespace(), c,
		))
		err := provider.Apply(ctx, cluster, nil, logr.Discard())
		Expect(err).To(MatchError(ContainSubstring("password")))
		Expect(err.Error()).NotTo(ContainSubstring("smoke-user"))

		remoteClient := remoteClientFor(ctx, c, cluster)
		secret := &corev1.Secret{}
		err = remoteClient.Get(ctx, ctrlclient.ObjectKey{Namespace: "kube-system", Name: cloudSecretName}, secret)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})

	It("submits the target minor tag on upgrade", func() {
		cluster := createCPICluster(ctx, c, "v1.36.2", "upgrade-creds")
		Expect(helpers.TestEnv.WithFakeRemoteClusterClient(cluster)).To(Succeed())
		createCredentials(ctx, c, cluster, "upgrade-creds", "user", "pass")
		createValuesTemplate(ctx, c)
		createHelmConfig(ctx, c, cfg)

		provider := New(c, cfg, config.NewHelmChartGetterFromConfigMap(
			cfg.HelmAddonsConfigMapName(), cfg.DefaultsNamespace(), c,
		))
		Expect(provider.Apply(ctx, cluster, nil, logr.Discard())).To(Succeed())

		proxies := &caaphv1.HelmChartProxyList{}
		Expect(c.List(ctx, proxies, ctrlclient.InNamespace(cluster.Namespace))).To(Succeed())
		Expect(proxies.Items).To(HaveLen(1))
		Expect(proxies.Items[0].Spec.ValuesTemplate).To(ContainSubstring("tag: v1.36.0"))
	})
})

func remoteClientFor(ctx context.Context, c ctrlclient.Client, cluster *clusterv1.Cluster) ctrlclient.Client {
	remoteClient, err := remote.NewClusterClient(ctx, "", c, ctrlclient.ObjectKeyFromObject(cluster))
	Expect(err).NotTo(HaveOccurred())
	return remoteClient
}

func createCPICluster(ctx context.Context, c ctrlclient.Client, version, secretName string) *clusterv1.Cluster {
	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: "cpi-",
			Namespace:    corev1.NamespaceDefault,
		},
		Spec: clusterv1.ClusterSpec{
			InfrastructureRef: clusterv1.ContractVersionedObjectReference{
				APIGroup: "infrastructure.cluster.x-k8s.io",
				Kind:     "VSphereCluster",
				Name:     "infra",
			},
			Topology: clusterv1.Topology{
				ClassRef: clusterv1.ClusterClassRef{Name: "vsphere-quick-start"},
				Version:  version,
				Variables: []clusterv1.ClusterVariable{{
					Name: v1alpha1.ClusterConfigVariableName,
					Value: apiextensionsv1.JSON{Raw: []byte(`{
						"vsphere": {
							"server": "vcenter.example.com",
							"controlPlaneEndpoint": {"host": "192.0.2.10", "port": 6443},
							"credentials": {"secretRef": {"name": "` + secretName + `"}}
						},
						"controlPlane": {
							"vsphere": {
								"machineDetails": {
									"datacenter": "dc1",
									"template": "tpl",
									"networks": [{"name": "net"}],
									"numCPUs": 2,
									"memoryMiB": 2048,
									"diskGiB": 20
								}
							}
						}
					}`)},
				}},
			},
		},
	}
	Expect(c.Create(ctx, cluster)).To(Succeed())
	if cluster.Annotations == nil {
		cluster.Annotations = map[string]string{}
	}
	cluster.Annotations[v1alpha1.ClusterUUIDAnnotationKey] = string(cluster.UID)
	Expect(c.Update(ctx, cluster)).To(Succeed())
	return cluster
}

func createCredentials(
	ctx context.Context,
	c ctrlclient.Client,
	cluster *clusterv1.Cluster,
	name, username, password string,
) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cluster.Namespace},
		Data: map[string][]byte{
			"username": []byte(username),
		},
	}
	if password != "" {
		secret.Data["password"] = []byte(password)
	}
	Expect(c.Create(ctx, secret)).To(Succeed())
}

func createValuesTemplate(ctx context.Context, c ctrlclient.Client) {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-vsphere-ccm-helm-values-template",
			Namespace: corev1.NamespaceDefault,
		},
		Data: map[string]string{
			"values.yaml": "config:\n  enabled: false\ndaemonset:\n  tag: \"{{ .CPIVersion }}\"\n",
		},
	}
	err := c.Create(ctx, cm)
	if apierrors.IsAlreadyExists(err) {
		return
	}
	Expect(err).NotTo(HaveOccurred())
}

func createHelmConfig(ctx context.Context, c ctrlclient.Client, cfg *Config) {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cfg.HelmAddonsConfigMapName(),
			Namespace: cfg.DefaultsNamespace(),
		},
		Data: map[string]string{
			string(config.VSphereCPI): "ChartName: vsphere-cpi\nChartVersion: 1.36.0\nRepositoryURL: https://kubernetes.github.io/cloud-provider-vsphere\n",
		},
	}
	err := c.Create(ctx, cm)
	if apierrors.IsAlreadyExists(err) {
		return
	}
	Expect(err).NotTo(HaveOccurred())
}
