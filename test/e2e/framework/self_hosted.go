//go:build e2e

// Copyright 2024 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package framework

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	clusterctlv1 "sigs.k8s.io/cluster-api/cmd/clusterctl/api/v1alpha3"
	capie2e "sigs.k8s.io/cluster-api/test/e2e"
	capie2eframework "sigs.k8s.io/cluster-api/test/framework"
	"sigs.k8s.io/cluster-api/test/framework/bootstrap"
	"sigs.k8s.io/cluster-api/test/framework/clusterctl"
	"sigs.k8s.io/cluster-api/util"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// SelfHostedSpecInput is the input for SelfHostedSpec.
type SelfHostedSpecInput struct {
	E2EConfig             *clusterctl.E2EConfig
	ClusterctlConfigPath  string
	BootstrapClusterProxy capie2eframework.ClusterProxy
	ArtifactFolder        string
	SkipCleanup           bool
	ControlPlaneWaiters   clusterctl.ControlPlaneWaiters
	Flavor                string

	// Cluster name allows to specify a deterministic clusterName.
	// If not set, a random one will be generated.
	ClusterName *string

	// InfrastructureProviders specifies the infrastructure to use for clusterctl
	// operations (Example: get cluster templates).
	// Note: In most cases this need not be specified. It only needs to be specified when
	// multiple infrastructure providers (ex: CAPD + in-memory) are installed on the cluster as clusterctl will not be
	// able to identify the default.
	InfrastructureProvider *string

	// SkipUpgrade skip the upgrade of the self-hosted clusters kubernetes version.
	// If true, the variable KUBERNETES_VERSION is expected to be set.
	// If false, the variables KUBERNETES_VERSION_UPGRADE_FROM, KUBERNETES_VERSION_UPGRADE_TO,
	// ETCD_VERSION_UPGRADE_TO and COREDNS_VERSION_UPGRADE_TO are expected to be set.
	// There are also (optional) variables CONTROL_PLANE_MACHINE_TEMPLATE_UPGRADE_TO and
	// WORKERS_MACHINE_TEMPLATE_UPGRADE_TO to change the infrastructure machine template
	// during the upgrade. Note that these templates need to have the clusterctl.cluster.x-k8s.io/move
	// label in order to be moved to the self hosted cluster (since they are not part of the owner chain).
	SkipUpgrade bool

	// ControlPlaneMachineCount is used in `config cluster` to configure the count of the control plane machines used in
	// the test.
	// Default is 1.
	ControlPlaneMachineCount *int64

	// WorkerMachineCount is used in `config cluster` to configure the count of the worker machines used in the test.
	// NOTE: If the WORKER_MACHINE_COUNT var is used multiple times in the cluster template, the absolute count of
	// worker machines is a multiple of WorkerMachineCount.
	// Default is 1.
	WorkerMachineCount *int64

	// PostClusterMoved is a function that is called after the cluster is moved to self-hosted.
	PostClusterMoved func(proxy capie2eframework.ClusterProxy, cluster *clusterv1.Cluster)
}

// SelfHostedSpecState holds the per-spec state tracked across BeforeEach, It, and AfterEach in SelfHostedSpec.
type SelfHostedSpecState struct {
	Input                   SelfHostedSpecInput
	Namespace               *corev1.Namespace
	CancelWatches           context.CancelFunc
	ClusterResources        *clusterctl.ApplyClusterTemplateAndWaitResult
	SelfHostedClusterProxy  capie2eframework.ClusterProxy
	SelfHostedNamespace     *corev1.Namespace
	SelfHostedCancelWatches context.CancelFunc
	SelfHostedCluster       *clusterv1.Cluster
}

// SelfHostedSpec implements a test that verifies Cluster API creating a cluster, pivoting to a self-hosted cluster.
func SelfHostedSpec(ctx context.Context, inputGetter func() SelfHostedSpecInput) {
	var (
		specName = "self-hosted"
		state    SelfHostedSpecState

		controlPlaneMachineCount int64
		workerMachineCount       int64

		kubernetesVersion string
	)

	BeforeEach(func() {
		state = SelfHostedSpecState{}
		Expect(ctx).NotTo(BeNil(), "ctx is required for %s spec", specName)
		state.Input = inputGetter()
		Expect(state.Input.E2EConfig).ToNot(
			BeNil(),
			"Invalid argument. input.E2EConfig can't be nil when calling %s spec", specName,
		)
		Expect(state.Input.ClusterctlConfigPath).To(
			BeAnExistingFile(),
			"Invalid argument. input.ClusterctlConfigPath must be an existing file when calling %s spec", specName,
		)
		Expect(state.Input.BootstrapClusterProxy).ToNot(
			BeNil(),
			"Invalid argument. input.BootstrapClusterProxy can't be nil when calling %s spec", specName,
		)
		Expect(os.MkdirAll(state.Input.ArtifactFolder, 0o750)).To(
			Succeed(),
			"Invalid argument. input.ArtifactFolder can't be created for %s spec", specName,
		)
		Expect(len(ptr.Deref(state.Input.ClusterName, ""))).To(
			BeNumerically("<=", 63),
			"Invalid argument. input.ClusterName %q can't be longer than 63 characters", state.Input.ClusterName,
		)

		// Use KubernetesVersion if no upgrade step is defined by test input.
		Expect(state.Input.E2EConfig.Variables).To(HaveKey(capie2e.KubernetesVersion))
		kubernetesVersion = state.Input.E2EConfig.MustGetVariable(capie2e.KubernetesVersion)

		// Setup a Namespace where to host objects for this spec and create a watcher for the namespace events.
		state.Namespace, state.CancelWatches = setupSpecNamespace(
			ctx,
			specName,
			state.Input.BootstrapClusterProxy,
			state.Input.ArtifactFolder,
		)
		state.ClusterResources = new(clusterctl.ApplyClusterTemplateAndWaitResult)

		if state.Input.ControlPlaneMachineCount == nil {
			controlPlaneMachineCount = 1
		} else {
			controlPlaneMachineCount = *state.Input.ControlPlaneMachineCount
		}

		if state.Input.WorkerMachineCount == nil {
			workerMachineCount = 1
		} else {
			workerMachineCount = *state.Input.WorkerMachineCount
		}
	})

	It("Should pivot the bootstrap cluster to a self-hosted cluster", func() {
		By("Creating a workload cluster")

		input := state.Input

		workloadClusterName := fmt.Sprintf("%s-%s", specName, util.RandomString(6))
		if input.ClusterName != nil {
			workloadClusterName = *input.ClusterName
		}

		clusterctlVariables := map[string]string{}

		// In case the infrastructure-docker provider is installed, ensure to add the preload images variable to load the
		// controller images into the nodes.
		// NOTE: we are checking the bootstrap cluster and assuming the workload cluster will be on the same infrastructure
		// provider. Also, given that we use it to set a variable, then it is up to cluster templates to use it or not.
		hasDockerInfrastructureProvider := hasProvider(
			ctx,
			input.BootstrapClusterProxy.GetClient(),
			"infrastructure-docker",
		)

		// In case the infrastructure-docker provider is installed, ensure to add the preload images variable to load the
		// controller images into the nodes.
		if hasDockerInfrastructureProvider {
			images := make([]string, len(input.E2EConfig.Images))
			for i, image := range input.E2EConfig.Images {
				images[i] = fmt.Sprintf("%q", image.Name)
			}
			clusterctlVariables["DOCKER_PRELOAD_IMAGES"] = `[` + strings.Join(images, ",") + `]`
		}

		infrastructureProvider := clusterctl.DefaultInfrastructureProvider
		if input.InfrastructureProvider != nil {
			infrastructureProvider = *input.InfrastructureProvider
		}
		clusterctl.ApplyClusterTemplateAndWait(ctx, clusterctl.ApplyClusterTemplateAndWaitInput{
			ClusterProxy: input.BootstrapClusterProxy,
			ConfigCluster: clusterctl.ConfigClusterInput{
				LogFolder: filepath.Join(
					input.ArtifactFolder,
					"clusters",
					input.BootstrapClusterProxy.GetName(),
				),
				ClusterctlConfigPath:     input.ClusterctlConfigPath,
				KubeconfigPath:           input.BootstrapClusterProxy.GetKubeconfigPath(),
				InfrastructureProvider:   infrastructureProvider,
				Flavor:                   input.Flavor,
				Namespace:                state.Namespace.Name,
				ClusterName:              workloadClusterName,
				KubernetesVersion:        kubernetesVersion,
				ControlPlaneMachineCount: &controlPlaneMachineCount,
				WorkerMachineCount:       &workerMachineCount,
				ClusterctlVariables:      clusterctlVariables,
			},
			ControlPlaneWaiters:     input.ControlPlaneWaiters,
			WaitForClusterIntervals: input.E2EConfig.GetIntervals(specName, "wait-cluster"),
			WaitForControlPlaneIntervals: input.E2EConfig.GetIntervals(
				specName,
				"wait-control-plane",
			),
			WaitForMachineDeployments: input.E2EConfig.GetIntervals(
				specName,
				"wait-worker-nodes",
			),
		}, state.ClusterResources)

		if infrastructureProvider == "docker" {
			By("Loading CAPI runtime extensions image to the workload cluster")
			Expect(bootstrap.LoadImagesToKindCluster(ctx, bootstrap.LoadImagesToKindClusterInput{
				Name:   workloadClusterName,
				Images: input.E2EConfig.Images,
			})).To(Succeed())
		}

		By("Turning the workload cluster into a management cluster")
		cluster := state.ClusterResources.Cluster
		// Get a ClusterBroker so we can interact with the workload cluster
		state.SelfHostedClusterProxy = input.BootstrapClusterProxy.GetWorkloadCluster(
			ctx,
			cluster.Namespace,
			cluster.Name,
			capie2eframework.WithMachineLogCollector(input.BootstrapClusterProxy.GetLogCollector()),
		)

		capie2e.Byf("Creating a namespace for hosting the %s test spec", specName)
		state.SelfHostedNamespace, state.SelfHostedCancelWatches = capie2eframework.CreateNamespaceAndWatchEvents(
			ctx,
			capie2eframework.CreateNamespaceAndWatchEventsInput{
				Creator:             state.SelfHostedClusterProxy.GetClient(),
				ClientSet:           state.SelfHostedClusterProxy.GetClientSet(),
				Name:                state.Namespace.Name,
				LogFolder:           filepath.Join(input.ArtifactFolder, "clusters", "bootstrap"),
				IgnoreAlreadyExists: true,
			},
		)

		By("Initializing the workload cluster")
		// watchesCtx is used in log streaming to be able to get canceld via cancelWatches after ending the test suite.
		watchesCtx, cancelWatches := context.WithCancel(ctx)
		defer cancelWatches()
		clusterctl.InitManagementClusterAndWatchControllerLogs(
			watchesCtx,
			clusterctl.InitManagementClusterAndWatchControllerLogsInput{
				ClusterProxy:         state.SelfHostedClusterProxy,
				ClusterctlConfigPath: input.ClusterctlConfigPath,
				CoreProvider: input.E2EConfig.GetProviderLatestVersionsByContract(
					"*",
					CoreProvider(input.E2EConfig),
				)[0],
				BootstrapProviders: input.E2EConfig.GetProviderLatestVersionsByContract(
					"*",
					BootstrapProviders(input.E2EConfig)...,
				),
				ControlPlaneProviders: input.E2EConfig.GetProviderLatestVersionsByContract(
					"*",
					ControlPlaneProviders(input.E2EConfig)...,
				),
				InfrastructureProviders: input.E2EConfig.GetProviderLatestVersionsByContract(
					"*",
					input.E2EConfig.InfrastructureProviders()...,
				),
				AddonProviders: input.E2EConfig.GetProviderLatestVersionsByContract(
					"*",
					input.E2EConfig.AddonProviders()...,
				),
				RuntimeExtensionProviders: input.E2EConfig.GetProviderLatestVersionsByContract(
					"*",
					input.E2EConfig.RuntimeExtensionProviders()...,
				),
				LogFolder: filepath.Join(
					input.ArtifactFolder,
					"clusters",
					cluster.Name,
				),
			},
			input.E2EConfig.GetIntervals(specName, "wait-controllers")...,
		)

		By("Ensure API servers are stable before doing move")
		// Nb. This check was introduced to prevent doing move to self-hosted in an aggressive way and thus avoid flakes.
		// More specifically, we were observing the test failing to get objects from the API server during move, so we
		// are now testing the API servers are stable before starting move.
		Consistently(func() error {
			kubeSystem := &corev1.Namespace{}
			return input.BootstrapClusterProxy.GetClient().
				Get(ctx, client.ObjectKey{Name: metav1.NamespaceSystem}, kubeSystem)
		}, "5s", "100ms").Should(BeNil(), "Failed to assert bootstrap API server stability")
		Consistently(func() error {
			kubeSystem := &corev1.Namespace{}
			return state.SelfHostedClusterProxy.GetClient().
				Get(ctx, client.ObjectKey{Name: metav1.NamespaceSystem}, kubeSystem)
		}, "5s", "100ms").Should(BeNil(), "Failed to assert self-hosted API server stability")

		By("Moving the cluster to self hosted")
		clusterctl.Move(ctx, clusterctl.MoveInput{
			LogFolder:            filepath.Join(input.ArtifactFolder, "clusters", "bootstrap"),
			ClusterctlConfigPath: input.ClusterctlConfigPath,
			FromKubeconfigPath:   input.BootstrapClusterProxy.GetKubeconfigPath(),
			ToKubeconfigPath:     state.SelfHostedClusterProxy.GetKubeconfigPath(),
			Namespace:            state.Namespace.Name,
		})

		By("Waiting for the cluster to be reconciled after moving to self hosted")
		state.SelfHostedCluster = capie2eframework.DiscoveryAndWaitForCluster(
			ctx,
			capie2eframework.DiscoveryAndWaitForClusterInput{
				Getter:    state.SelfHostedClusterProxy.GetClient(),
				Namespace: state.SelfHostedNamespace.Name,
				Name:      cluster.Name,
			},
			input.E2EConfig.GetIntervals(specName, "wait-cluster")...,
		)

		if input.PostClusterMoved != nil {
			By("Running the post-cluster moved function")
			input.PostClusterMoved(
				state.SelfHostedClusterProxy,
				state.SelfHostedCluster,
			)
		}

		By("PASSED!")
	})

	AfterEach(func() {
		CleanupSelfHostedSpec(ctx, specName, &state)
	})
}

// CleanupSelfHostedSpec pivots any self-hosted cluster back to bootstrap, dumps resources, cleans up the spec
// namespace, and resets state so retries (such as --flake-attempts) never observe stale pointers.
func CleanupSelfHostedSpec(
	ctx context.Context,
	specName string,
	state *SelfHostedSpecState,
) {
	if state == nil {
		return
	}
	defer func() {
		*state = SelfHostedSpecState{}
	}()

	cancelWatches := state.CancelWatches
	if cancelWatches != nil {
		defer cancelWatches()
	}

	input := state.Input
	namespace := state.Namespace
	cluster := clusterFromResult(state.ClusterResources)

	defer func() {
		// Dumps all the resources in the spec namespace, then cleanups the cluster object and the spec namespace itself.
		dumpSpecResourcesAndCleanup(
			ctx,
			specName,
			input.BootstrapClusterProxy,
			input.ClusterctlConfigPath,
			input.ArtifactFolder,
			namespace,
			nil,
			cluster,
			intervalsGetterFromConfig(input.E2EConfig),
			input.SkipCleanup,
		)
	}()

	selfHostedCancelWatches := state.SelfHostedCancelWatches
	if selfHostedCancelWatches != nil {
		defer selfHostedCancelWatches()
	}

	if state.SelfHostedNamespace != nil {
		// Dump all Cluster API related resources to artifacts before pivoting back.
		dumpAllResources(
			ctx,
			state.SelfHostedClusterProxy,
			input.ClusterctlConfigPath,
			input.ArtifactFolder,
			namespace,
			cluster,
		)
	}
	if state.SelfHostedCluster != nil &&
		cluster != nil &&
		state.SelfHostedNamespace != nil &&
		namespace != nil &&
		input.BootstrapClusterProxy != nil &&
		state.SelfHostedClusterProxy != nil &&
		input.E2EConfig != nil {
		specByf("Ensure API servers are stable before doing move")
		// Nb. This check was introduced to prevent doing move back to bootstrap in an aggressive way and thus avoid
		// flakes. More specifically, we were observing the test failing to get objects from the API server during move,
		// so we are now testing the API servers are stable before starting move.
		Consistently(func() error {
			kubeSystem := &corev1.Namespace{}
			return input.BootstrapClusterProxy.GetClient().
				Get(ctx, client.ObjectKey{Name: metav1.NamespaceSystem}, kubeSystem)
		}, "5s", "100ms").Should(BeNil(), "Failed to assert bootstrap API server stability")
		Consistently(func() error {
			kubeSystem := &corev1.Namespace{}
			return state.SelfHostedClusterProxy.GetClient().
				Get(ctx, client.ObjectKey{Name: metav1.NamespaceSystem}, kubeSystem)
		}, "5s", "100ms").Should(BeNil(), "Failed to assert self-hosted API server stability")

		specByf("Moving the cluster back to bootstrap")
		clusterctl.Move(ctx, clusterctl.MoveInput{
			LogFolder: filepath.Join(
				input.ArtifactFolder,
				"clusters",
				cluster.Name,
			),
			ClusterctlConfigPath: input.ClusterctlConfigPath,
			FromKubeconfigPath:   state.SelfHostedClusterProxy.GetKubeconfigPath(),
			ToKubeconfigPath:     input.BootstrapClusterProxy.GetKubeconfigPath(),
			Namespace:            state.SelfHostedNamespace.Name,
		})

		specByf("Waiting for the cluster to be reconciled after moving back to bootstrap")
		cluster = capie2eframework.DiscoveryAndWaitForCluster(
			ctx,
			capie2eframework.DiscoveryAndWaitForClusterInput{
				Getter:    input.BootstrapClusterProxy.GetClient(),
				Namespace: namespace.Name,
				Name:      cluster.Name,
			},
			input.E2EConfig.GetIntervals(specName, "wait-cluster")...,
		)
		state.ClusterResources.Cluster = cluster
	}
}

func clusterFromResult(result *clusterctl.ApplyClusterTemplateAndWaitResult) *clusterv1.Cluster {
	if result == nil {
		return nil
	}
	return result.Cluster
}

func intervalsGetterFromConfig(
	cfg *clusterctl.E2EConfig,
) func(spec, key string) []interface{} {
	if cfg == nil {
		return nil
	}
	return cfg.GetIntervals
}

func hasProvider(ctx context.Context, c client.Client, providerName string) bool {
	providerList := clusterctlv1.ProviderList{}
	Eventually(func() error {
		return c.List(ctx, &providerList)
	}, "1m", "5s").Should(Succeed(), "Failed to list the Providers")

	return slices.ContainsFunc(providerList.Items, func(provider clusterctlv1.Provider) bool {
		return provider.GetName() == providerName
	})
}

func setupSpecNamespace(
	ctx context.Context,
	specName string,
	clusterProxy capie2eframework.ClusterProxy,
	artifactFolder string,
) (*corev1.Namespace, context.CancelFunc) {
	capie2e.Byf("Creating a namespace for hosting the %q test spec", specName)
	namespace, cancelWatches := capie2eframework.CreateNamespaceAndWatchEvents(
		ctx,
		capie2eframework.CreateNamespaceAndWatchEventsInput{
			Creator:   clusterProxy.GetClient(),
			ClientSet: clusterProxy.GetClientSet(),
			Name:      fmt.Sprintf("%s-%s", specName, util.RandomString(6)),
			LogFolder: filepath.Join(artifactFolder, "clusters", clusterProxy.GetName()),
		},
	)

	return namespace, cancelWatches
}

func specByf(format string, a ...any) {
	if CurrentSpecReport().LeafNodeType != 0 {
		capie2e.Byf(format, a...)
	}
}

// dumpAllResources dumps all the resources in the spec namespace and the workload cluster.
func dumpAllResources(
	ctx context.Context,
	clusterProxy capie2eframework.ClusterProxy,
	clusterctlConfigPath string,
	artifactFolder string,
	namespace *corev1.Namespace,
	cluster *clusterv1.Cluster,
) {
	if clusterProxy == nil || namespace == nil {
		return
	}

	if cluster != nil {
		specByf("Dumping logs from the %q workload cluster", cluster.Name)

		// Dump all the logs from the workload cluster.
		clusterProxy.CollectWorkloadClusterLogs(
			ctx,
			cluster.Namespace,
			cluster.Name,
			filepath.Join(artifactFolder, "clusters", cluster.Name),
		)
	}

	specByf("Dumping all the Cluster API resources in the %q namespace", namespace.Name)

	// Dump all Cluster API related resources to artifacts.
	capie2eframework.DumpAllResources(ctx, capie2eframework.DumpAllResourcesInput{
		Lister:               clusterProxy.GetClient(),
		KubeConfigPath:       clusterProxy.GetKubeconfigPath(),
		ClusterctlConfigPath: clusterctlConfigPath,
		Namespace:            namespace.Name,
		LogPath:              filepath.Join(artifactFolder, "clusters", clusterProxy.GetName(), "resources"),
	})

	// If the cluster still exists and has a workload kubeconfig Secret, dump pods and nodes of the workload cluster.
	if cluster != nil {
		if err := clusterProxy.GetClient().Get(
			ctx, client.ObjectKeyFromObject(cluster), &clusterv1.Cluster{},
		); err == nil {
			kubeconfigKey := client.ObjectKey{
				Namespace: cluster.Namespace,
				Name:      fmt.Sprintf("%s-kubeconfig", cluster.Name),
			}
			if err := clusterProxy.GetClient().Get(ctx, kubeconfigKey, &corev1.Secret{}); err == nil {
				specByf("Dumping Pods and Nodes of Cluster %s", klog.KObj(cluster))
				capie2eframework.DumpResourcesForCluster(ctx, capie2eframework.DumpResourcesForClusterInput{
					Lister: clusterProxy.GetWorkloadCluster(ctx, cluster.Namespace, cluster.Name).
						GetClient(),
					LogPath: filepath.Join(artifactFolder, "clusters", cluster.Name, "resources"),
					Resources: []capie2eframework.DumpNamespaceAndGVK{
						{
							GVK: schema.GroupVersionKind{
								Version: corev1.SchemeGroupVersion.Version,
								Kind:    "Pod",
							},
						},
						{
							GVK: schema.GroupVersionKind{
								Version: corev1.SchemeGroupVersion.Version,
								Kind:    "Node",
							},
						},
					},
				})
			}
		}
	}
}

// dumpSpecResourcesAndCleanup dumps all the resources in the spec namespace and cleans up the spec namespace.
func dumpSpecResourcesAndCleanup(
	ctx context.Context,
	specName string,
	clusterProxy capie2eframework.ClusterProxy,
	clusterctlConfigPath string,
	artifactFolder string,
	namespace *corev1.Namespace,
	cancelWatches context.CancelFunc,
	cluster *clusterv1.Cluster,
	intervalsGetter func(spec, key string) []interface{},
	skipCleanup bool,
) {
	if cancelWatches != nil {
		defer cancelWatches()
	}
	if clusterProxy == nil || namespace == nil {
		return
	}

	if !skipCleanup {
		defer func() {
			specByf("Deleting namespace used for hosting the %q test spec", specName)
			capie2eframework.DeleteNamespace(ctx, capie2eframework.DeleteNamespaceInput{
				Deleter: clusterProxy.GetClient(),
				Name:    namespace.Name,
			})
		}()
		if intervalsGetter != nil {
			defer func() {
				// While https://github.com/kubernetes-sigs/cluster-api/issues/2955 is addressed in future iterations, there is a
				// chance that cluster variable is not set even if the cluster exists, so we are calling deleteAllClustersAndWait
				// instead of DeleteClusterAndWait.
				deleteAllClustersAndWait(
					ctx,
					capie2eframework.DeleteAllClustersAndWaitInput{
						ClusterProxy:         clusterProxy,
						ClusterctlConfigPath: clusterctlConfigPath,
						Namespace:            namespace.Name,
						ArtifactFolder:       artifactFolder,
					},
					intervalsGetter(specName, "wait-delete-cluster")...,
				)
			}()
		}
	}

	// Dump all the resources in the spec namespace and the workload cluster.
	dumpAllResources(ctx, clusterProxy, clusterctlConfigPath, artifactFolder, namespace, cluster)
}

func deleteAllClustersAndWait(
	ctx context.Context,
	input capie2eframework.DeleteAllClustersAndWaitInput,
	intervals ...interface{},
) {
	clusters := capie2eframework.GetAllClustersByNamespace(
		ctx,
		capie2eframework.GetAllClustersByNamespaceInput{
			Lister:    input.ClusterProxy.GetClient(),
			Namespace: input.Namespace,
		},
	)
	for _, c := range clusters {
		specByf("Deleting cluster %s", klog.KObj(c))
		Expect(client.IgnoreNotFound(input.ClusterProxy.GetClient().Delete(ctx, c))).To(Succeed())
	}
	for _, c := range clusters {
		specByf("Waiting for cluster %s to be deleted", klog.KObj(c))
		Eventually(func() bool {
			return apierrors.IsNotFound(
				input.ClusterProxy.GetClient().Get(
					ctx,
					client.ObjectKeyFromObject(c),
					&clusterv1.Cluster{},
				),
			)
		}, intervals...).Should(BeTrue(), func() string {
			return dumpArtifactsOnDeletionTimeout(
				ctx,
				input.ClusterProxy,
				c,
				input.ClusterctlConfigPath,
				input.ArtifactFolder,
			)
		})
	}
}

func dumpArtifactsOnDeletionTimeout(
	ctx context.Context,
	clusterProxy capie2eframework.ClusterProxy,
	cluster *clusterv1.Cluster,
	clusterctlConfigPath, artifactFolder string,
) string {
	if artifactFolder != "" {
		capie2eframework.DumpAllResources(ctx, capie2eframework.DumpAllResourcesInput{
			Lister:               clusterProxy.GetClient(),
			KubeConfigPath:       clusterProxy.GetKubeconfigPath(),
			ClusterctlConfigPath: clusterctlConfigPath,
			Namespace:            cluster.Namespace,
			LogPath: filepath.Join(
				artifactFolder,
				"clusters-afterDeletionTimedOut",
				cluster.Name,
				"resources",
			),
		})
	}
	fetched := &clusterv1.Cluster{}
	if err := clusterProxy.GetClient().Get(
		ctx,
		client.ObjectKeyFromObject(cluster),
		fetched,
	); err == nil {
		if c := conditions.Get(fetched, clusterv1.MachineDeletingCondition); c != nil {
			return fmt.Sprintf(
				"waiting for cluster deletion timed out:\ncondition: %s\nmessage: %s",
				c.Type,
				c.Message,
			)
		}
	}
	return "waiting for cluster deletion timed out"
}
