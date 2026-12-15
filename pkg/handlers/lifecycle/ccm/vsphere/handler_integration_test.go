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
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/cluster-api/controllers/remote"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/lifecycle/ccm"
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

	AfterEach(func() {
		deleteFixedRemoteObjects(ctx, c)
	})

	It("writes the Secret before a missing helm-config ConfigMap, then converges", func() {
		cluster := createCPICluster(ctx, c, "v1.35.3", "creds", "vsphere-quick-start")
		Expect(helpers.TestEnv.WithFakeRemoteClusterClient(cluster)).To(Succeed())
		createCredentials(ctx, c, cluster, "creds", map[string][]byte{
			"username": []byte("smoke-user"),
			"password": []byte("smoke-pass"),
		})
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

	DescribeTable("does not write a remote Secret when a credential key is absent or empty",
		func(data map[string][]byte, key, otherValue string) {
			cluster := createCPICluster(ctx, c, "v1.35.3", "bad-creds", "vsphere-quick-start")
			Expect(helpers.TestEnv.WithFakeRemoteClusterClient(cluster)).To(Succeed())
			createCredentials(ctx, c, cluster, "bad-creds", data)

			provider := New(c, cfg, config.NewHelmChartGetterFromConfigMap(
				cfg.HelmAddonsConfigMapName(), cfg.DefaultsNamespace(), c,
			))
			err := provider.Apply(ctx, cluster, nil, logr.Discard())
			Expect(err).To(MatchError(ContainSubstring(key)))
			Expect(err.Error()).NotTo(ContainSubstring(otherValue))

			remoteClient := remoteClientFor(ctx, c, cluster)
			secret := &corev1.Secret{}
			err = remoteClient.Get(ctx, ctrlclient.ObjectKey{Namespace: "kube-system", Name: cloudSecretName}, secret)
			Expect(apierrors.IsNotFound(err)).To(BeTrue())
		},
		Entry("username absent", map[string][]byte{"password": []byte("secret-pass")}, "username", "secret-pass"),
		Entry("username empty", map[string][]byte{"username": {}, "password": []byte("secret-pass")}, "username", "secret-pass"),
		Entry("password absent", map[string][]byte{"username": []byte("secret-user")}, "password", "secret-user"),
		Entry("password empty", map[string][]byte{"username": []byte("secret-user"), "password": {}}, "password", "secret-user"),
	)

	It("replaces extra keys owned by another field manager", func() {
		cluster := createCPICluster(ctx, c, "v1.35.3", "seed-creds", "vsphere-quick-start")
		Expect(helpers.TestEnv.WithFakeRemoteClusterClient(cluster)).To(Succeed())
		createCredentials(ctx, c, cluster, "seed-creds", map[string][]byte{
			"username": []byte("seed-user"),
			"password": []byte("seed-pass"),
		})
		createValuesTemplate(ctx, c)
		createHelmConfig(ctx, c, cfg)
		ensureNamespace(ctx, c, "kube-system")

		seed := &corev1.Secret{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      cloudSecretName,
				Namespace: "kube-system",
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{
				"server_0":   []byte("old"),
				"username_0": []byte("old"),
				"password_0": []byte("old"),
				"extra":      []byte("true"),
			},
		}
		Expect(c.Patch(ctx, seed, ctrlclient.Apply, ctrlclient.FieldOwner("someone-else"), ctrlclient.ForceOwnership)).
			To(Succeed())

		provider := New(c, cfg, config.NewHelmChartGetterFromConfigMap(
			cfg.HelmAddonsConfigMapName(), cfg.DefaultsNamespace(), c,
		))
		Expect(provider.Apply(ctx, cluster, nil, logr.Discard())).To(Succeed())

		got := &corev1.Secret{}
		Expect(c.Get(ctx, ctrlclient.ObjectKey{Namespace: "kube-system", Name: cloudSecretName}, got)).To(Succeed())
		Expect(got.Data).To(Equal(map[string][]byte{
			"server_0":   []byte("vcenter.example.com"),
			"username_0": []byte("seed-user"),
			"password_0": []byte("seed-pass"),
		}))
	})

	It("upgrades an installed proxy through BeforeClusterUpgrade", func() {
		class := createOptInClass(ctx, c)
		cluster := createCPICluster(ctx, c, "v1.35.3", "upgrade-creds", class.Name)
		Expect(helpers.TestEnv.WithFakeRemoteClusterClient(cluster)).To(Succeed())
		createCredentials(ctx, c, cluster, "upgrade-creds", map[string][]byte{
			"username": []byte("user"),
			"password": []byte("pass"),
		})
		createValuesTemplate(ctx, c)
		createHelmConfig(ctx, c, cfg)

		provider := New(c, cfg, config.NewHelmChartGetterFromConfigMap(
			cfg.HelmAddonsConfigMapName(), cfg.DefaultsNamespace(), c,
		))
		handler := ccm.New(c, map[string]ccm.CCMProvider{v1alpha1.CCMProviderVSphere: provider})

		initialized := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
		handler.AfterControlPlaneInitialized(ctx, &runtimehooksv1.AfterControlPlaneInitializedRequest{
			Cluster: *cluster,
		}, initialized)
		Expect(initialized.Status).NotTo(Equal(runtimehooksv1.ResponseStatusFailure), initialized.Message)

		proxies := &caaphv1.HelmChartProxyList{}
		Expect(c.List(ctx, proxies, ctrlclient.InNamespace(cluster.Namespace))).To(Succeed())
		Expect(proxies.Items).To(HaveLen(1))
		proxyName := proxies.Items[0].Name
		Expect(cpiTag(proxies.Items[0].Spec.ValuesTemplate)).To(Equal("v1.35.1"))

		upgraded := cluster.DeepCopy()
		upgraded.Spec.Topology.Version = "v1.36.2"
		upgrade := &runtimehooksv1.BeforeClusterUpgradeResponse{}
		handler.BeforeClusterUpgrade(ctx, &runtimehooksv1.BeforeClusterUpgradeRequest{
			Cluster: *upgraded,
		}, upgrade)
		Expect(upgrade.Status).NotTo(Equal(runtimehooksv1.ResponseStatusFailure), upgrade.Message)

		Expect(c.List(ctx, proxies, ctrlclient.InNamespace(cluster.Namespace))).To(Succeed())
		Expect(proxies.Items).To(HaveLen(1))
		Expect(proxies.Items[0].Name).To(Equal(proxyName))
		Expect(cpiTag(proxies.Items[0].Spec.ValuesTemplate)).To(Equal("v1.36.0"))
	})
})

func cpiTag(valuesTemplate string) string {
	var parsed struct {
		Daemonset struct {
			Tag string `json:"tag"`
		} `json:"daemonset"`
	}
	Expect(yaml.Unmarshal([]byte(valuesTemplate), &parsed)).To(Succeed())
	return parsed.Daemonset.Tag
}

func deleteFixedRemoteObjects(ctx context.Context, c ctrlclient.Client) {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: cloudSecretName, Namespace: "kube-system"}}
	err := c.Delete(ctx, secret)
	if err != nil {
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	}
	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: cloudConfigMapName, Namespace: "kube-system"}}
	err = c.Delete(ctx, configMap)
	if err != nil {
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	}
	proxies := &caaphv1.HelmChartProxyList{}
	Expect(c.List(ctx, proxies, ctrlclient.InNamespace(corev1.NamespaceDefault))).To(Succeed())
	for i := range proxies.Items {
		Expect(c.Delete(ctx, &proxies.Items[i])).To(Succeed())
	}
}

func ensureNamespace(ctx context.Context, c ctrlclient.Client, name string) {
	err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	if err != nil {
		Expect(apierrors.IsAlreadyExists(err)).To(BeTrue())
	}
}

func createOptInClass(ctx context.Context, c ctrlclient.Client) *clusterv1.ClusterClass {
	class := &clusterv1.ClusterClass{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "vsphere-class-", Namespace: corev1.NamespaceDefault},
		Spec: clusterv1.ClusterClassSpec{
			Infrastructure: clusterv1.InfrastructureClass{
				TemplateRef: clusterv1.ClusterClassTemplateReference{
					APIVersion: "infrastructure.cluster.x-k8s.io/v1beta2",
					Kind:       "VSphereClusterTemplate",
					Name:       "infra",
				},
			},
			ControlPlane: clusterv1.ControlPlaneClass{
				TemplateRef: clusterv1.ClusterClassTemplateReference{
					APIVersion: "controlplane.cluster.x-k8s.io/v1beta2",
					Kind:       "KubeadmControlPlaneTemplate",
					Name:       "cp",
				},
			},
			Patches: []clusterv1.ClusterClassPatch{{
				Name: "cluster-config",
				External: &clusterv1.ExternalPatchDefinition{
					DiscoverVariablesExtension: "vsphereclusterconfigvars-dv.cluster-api-runtime-extensions-nutanix",
					GeneratePatchesExtension:   "vsphereclusterv7configpatch-gp.cluster-api-runtime-extensions-nutanix",
				},
			}},
		},
	}
	Expect(c.Create(ctx, class)).To(Succeed())
	return class
}

func remoteClientFor(ctx context.Context, c ctrlclient.Client, cluster *clusterv1.Cluster) ctrlclient.Client {
	remoteClient, err := remote.NewClusterClient(ctx, "", c, ctrlclient.ObjectKeyFromObject(cluster))
	Expect(err).NotTo(HaveOccurred())
	return remoteClient
}

func createCPICluster(
	ctx context.Context,
	c ctrlclient.Client,
	version, secretName, className string,
) *clusterv1.Cluster {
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
				ClassRef: clusterv1.ClusterClassRef{Name: className},
				Version:  version,
				Variables: []clusterv1.ClusterVariable{{
					Name: v1alpha1.ClusterConfigVariableName,
					Value: apiextensionsv1.JSON{Raw: []byte(`{
						"vsphere": {
							"server": "vcenter.example.com",
							"controlPlaneEndpoint": {"host": "192.0.2.10", "port": 6443},
							"credentials": {"secretRef": {"name": "` + secretName + `"}}
						},
						"addons": {"ccm": {}},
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
	name string,
	data map[string][]byte,
) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cluster.Namespace},
		Data:       data,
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
