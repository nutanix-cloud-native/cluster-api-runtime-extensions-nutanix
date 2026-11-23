//go:build e2e

// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package framework

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
	capie2e "sigs.k8s.io/cluster-api/test/e2e"
	capie2eframework "sigs.k8s.io/cluster-api/test/framework"
	"sigs.k8s.io/cluster-api/test/framework/clusterctl"
	"sigs.k8s.io/cluster-api/util"
)

// QuickStartSpecState holds the per-spec state tracked across BeforeEach, It, and AfterEach in QuickStartSpec.
type QuickStartSpecState struct {
	Input                 capie2e.QuickStartSpecInput
	Namespace             *corev1.Namespace
	ClusterClassNamespace *corev1.Namespace
	CancelWatches         context.CancelFunc
	ClusterResources      *clusterctl.ApplyClusterTemplateAndWaitResult
}

// QuickStartSpec wraps the Cluster API quick-start e2e workflow with nil-safe AfterEach cleanup
// so failures or Skips in BeforeEach (such as infrastructure IP reservation timeouts) do not
// panic dereferencing uninitialized spec state.
func QuickStartSpec(ctx context.Context, inputGetter func() capie2e.QuickStartSpecInput) {
	var (
		specName = "quick-start"
		state    QuickStartSpecState
	)

	BeforeEach(func() {
		state = QuickStartSpecState{}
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
		Expect(state.Input.E2EConfig.Variables).To(HaveKey(capie2e.KubernetesVersion))
		Expect(state.Input.ExtensionServiceNamespace).To(
			BeEmpty(),
			"ExtensionServiceNamespace is not supported by QuickStartSpec",
		)
		Expect(state.Input.ExtensionServiceName).To(
			BeEmpty(),
			"ExtensionServiceName is not supported by QuickStartSpec",
		)

		state.Namespace, state.CancelWatches = capie2eframework.SetupSpecNamespace(
			ctx,
			specName,
			state.Input.BootstrapClusterProxy,
			state.Input.ArtifactFolder,
			state.Input.PostNamespaceCreated,
		)

		if state.Input.DeployClusterClassInSeparateNamespace {
			state.ClusterClassNamespace = capie2eframework.CreateNamespace(
				ctx,
				capie2eframework.CreateNamespaceInput{
					Creator: state.Input.BootstrapClusterProxy.GetClient(),
					Name:    fmt.Sprintf("%s-clusterclass", state.Namespace.Name),
				},
				"40s",
				"10s",
			)
			Expect(state.ClusterClassNamespace).ToNot(BeNil(), "Failed to create namespace")
		}

		state.ClusterResources = new(clusterctl.ApplyClusterTemplateAndWaitResult)
	})

	It("Should create a workload cluster", func() {
		By("Creating a workload cluster")

		input := state.Input

		infrastructureProvider := clusterctl.DefaultInfrastructureProvider
		if input.InfrastructureProvider != nil {
			infrastructureProvider = *input.InfrastructureProvider
		}

		flavor := clusterctl.DefaultFlavor
		if input.Flavor != nil {
			flavor = *input.Flavor
		}

		controlPlaneMachineCount := ptr.To[int64](1)
		if input.ControlPlaneMachineCount != nil {
			controlPlaneMachineCount = input.ControlPlaneMachineCount
		}

		workerMachineCount := ptr.To[int64](1)
		if input.WorkerMachineCount != nil {
			workerMachineCount = input.WorkerMachineCount
		}

		clusterName := fmt.Sprintf("%s-%s", specName, util.RandomString(6))
		if input.ClusterName != nil {
			clusterName = *input.ClusterName
		}

		variables := map[string]string{
			"EXTENSION_CONFIG_NAME": input.ExtensionConfigName,
		}
		maps.Copy(variables, input.ClusterctlVariables)

		if input.DeployClusterClassInSeparateNamespace {
			variables["CLUSTER_CLASS_NAMESPACE"] = state.ClusterClassNamespace.Name
			By("Creating a cluster referencing a ClusterClass from another namespace")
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
				ClusterctlVariables:      variables,
				KubeconfigPath:           input.BootstrapClusterProxy.GetKubeconfigPath(),
				InfrastructureProvider:   infrastructureProvider,
				Flavor:                   flavor,
				Namespace:                state.Namespace.Name,
				ClusterName:              clusterName,
				KubernetesVersion:        input.E2EConfig.MustGetVariable(capie2e.KubernetesVersion),
				ControlPlaneMachineCount: controlPlaneMachineCount,
				WorkerMachineCount:       workerMachineCount,
			},
			ControlPlaneWaiters:          input.ControlPlaneWaiters,
			WaitForClusterIntervals:      input.E2EConfig.GetIntervals(specName, "wait-cluster"),
			WaitForControlPlaneIntervals: input.E2EConfig.GetIntervals(specName, "wait-control-plane"),
			WaitForMachineDeployments:    input.E2EConfig.GetIntervals(specName, "wait-worker-nodes"),
			PostMachinesProvisioned: func() {
				if input.PostMachinesProvisioned != nil {
					input.PostMachinesProvisioned(
						input.BootstrapClusterProxy,
						state.Namespace.Name,
						clusterName,
					)
				}
			},
		}, state.ClusterResources)

		capie2e.Byf("Verify Cluster Available condition is true")
		capie2eframework.VerifyClusterAvailable(ctx, capie2eframework.VerifyClusterAvailableInput{
			Getter:    input.BootstrapClusterProxy.GetClient(),
			Name:      state.ClusterResources.Cluster.Name,
			Namespace: state.ClusterResources.Cluster.Namespace,
		})

		capie2e.Byf("Verify Machines Ready condition is true")
		capie2eframework.VerifyMachinesReady(ctx, capie2eframework.VerifyMachinesReadyInput{
			Lister:    input.BootstrapClusterProxy.GetClient(),
			Name:      state.ClusterResources.Cluster.Name,
			Namespace: state.ClusterResources.Cluster.Namespace,
		})

		By("PASSED!")
	})

	AfterEach(func() {
		CleanupQuickStartSpec(ctx, specName, &state)
	})
}

// CleanupQuickStartSpec dumps spec resources, deletes the test namespaces created by QuickStartSpec, and resets state
// so retries (such as --flake-attempts) never observe stale pointers from a prior attempt.
func CleanupQuickStartSpec(
	ctx context.Context,
	specName string,
	state *QuickStartSpecState,
) {
	if state == nil {
		return
	}
	defer func() {
		*state = QuickStartSpecState{}
	}()
	if state.CancelWatches != nil {
		cancelWatches := state.CancelWatches
		defer cancelWatches()
	}

	input := state.Input
	if !input.SkipCleanup &&
		input.DeployClusterClassInSeparateNamespace &&
		state.ClusterClassNamespace != nil &&
		input.BootstrapClusterProxy != nil {
		ccNamespaceName := state.ClusterClassNamespace.Name
		proxy := input.BootstrapClusterProxy
		defer func() {
			specByf("Deleting namespace used for hosting the %q test spec ClusterClass", specName)
			capie2eframework.DeleteNamespace(ctx, capie2eframework.DeleteNamespaceInput{
				Deleter: proxy.GetClient(),
				Name:    ccNamespaceName,
			})
		}()
	}

	dumpSpecResourcesAndCleanup(
		ctx,
		specName,
		input.BootstrapClusterProxy,
		input.ClusterctlConfigPath,
		input.ArtifactFolder,
		state.Namespace,
		nil,
		clusterFromResult(state.ClusterResources),
		intervalsGetterFromConfig(input.E2EConfig),
		input.SkipCleanup,
	)
}
