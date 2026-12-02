//go:build e2e

// Copyright 2024 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"context"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	crsv1 "sigs.k8s.io/cluster-api/api/addons/v1beta2"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/test/framework"

	helmaddonsv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
)

const (
	tigeraOperatorName     = "tigera-operator"
	calicoSystemNamespace  = "calico-system"
	flowCNISystemNamespace = "flow-cni-system"
	ovnKubernetesNamespace = "ovn-kubernetes"
	multusName             = "multus"
)

type WaitForCNIToBeReadyInWorkloadClusterInput struct {
	CNI                         *v1alpha1.CNI
	WorkloadCluster             *clusterv1.Cluster
	ClusterProxy                framework.ClusterProxy
	DeploymentIntervals         []interface{}
	DaemonSetIntervals          []interface{}
	StatefulSetIntervals        []interface{}
	HelmReleaseIntervals        []interface{}
	ClusterResourceSetIntervals []interface{}
}

func WaitForCNIToBeReadyInWorkloadCluster(
	ctx context.Context,
	input WaitForCNIToBeReadyInWorkloadClusterInput, //nolint:gocritic // This hugeParam is OK in tests.
) {
	if input.CNI == nil {
		return
	}

	switch input.CNI.Provider {
	case v1alpha1.CNIProviderCalico:
		waitForCalicoToBeReadyInWorkloadCluster(
			ctx,
			waitForCalicoToBeReadyInWorkloadClusterInput{
				strategy:                    input.CNI.Strategy,
				workloadCluster:             input.WorkloadCluster,
				clusterProxy:                input.ClusterProxy,
				deploymentIntervals:         input.DeploymentIntervals,
				daemonSetIntervals:          input.DaemonSetIntervals,
				helmReleaseIntervals:        input.HelmReleaseIntervals,
				clusterResourceSetIntervals: input.ClusterResourceSetIntervals,
			},
		)
	case v1alpha1.CNIProviderCilium:
		waitForCiliumToBeReadyInWorkloadCluster(
			ctx,
			waitForCiliumToBeReadyInWorkloadClusterInput{
				strategy:                    input.CNI.Strategy,
				workloadCluster:             input.WorkloadCluster,
				clusterProxy:                input.ClusterProxy,
				deploymentIntervals:         input.DeploymentIntervals,
				daemonSetIntervals:          input.DaemonSetIntervals,
				helmReleaseIntervals:        input.HelmReleaseIntervals,
				clusterResourceSetIntervals: input.ClusterResourceSetIntervals,
			},
		)
	case v1alpha1.CNIProviderFlow:
		waitForFlowToBeReadyInWorkloadCluster(
			ctx,
			waitForFlowToBeReadyInWorkloadClusterInput{
				strategy:                    input.CNI.Strategy,
				workloadCluster:             input.WorkloadCluster,
				clusterProxy:                input.ClusterProxy,
				deploymentIntervals:         input.DeploymentIntervals,
				daemonSetIntervals:          input.DaemonSetIntervals,
				statefulSetIntervals:        input.StatefulSetIntervals,
				helmReleaseIntervals:        input.HelmReleaseIntervals,
				clusterResourceSetIntervals: input.ClusterResourceSetIntervals,
			},
		)
	default:
		Fail(
			fmt.Sprintf(
				"Do not know how to wait for CNI provider %s to be ready",
				input.CNI.Provider,
			),
		)
	}

	if input.CNI.Multus != nil {
		waitForMultusToBeReadyInWorkloadCluster(
			ctx,
			waitForMultusToBeReadyInWorkloadClusterInput{
				strategy:             input.CNI.Multus.Strategy,
				workloadCluster:      input.WorkloadCluster,
				clusterProxy:         input.ClusterProxy,
				daemonSetIntervals:   input.DaemonSetIntervals,
				helmReleaseIntervals: input.HelmReleaseIntervals,
			},
		)
	} else {
		assertMultusNotDeployedInWorkloadCluster(ctx, input.ClusterProxy, input.WorkloadCluster)
	}
}

func assertMultusNotDeployedInWorkloadCluster(
	ctx context.Context,
	clusterProxy framework.ClusterProxy,
	workloadCluster *clusterv1.Cluster,
) {
	hcpName := fmt.Sprintf(
		"%s-%s",
		multusName,
		workloadCluster.Annotations[v1alpha1.ClusterUUIDAnnotationKey],
	)
	err := clusterProxy.GetClient().Get(
		ctx,
		types.NamespacedName{
			Name:      hcpName,
			Namespace: workloadCluster.Namespace,
		},
		&helmaddonsv1.HelmChartProxy{},
	)
	Expect(apierrors.IsNotFound(err)).To(
		BeTrue(),
		"expected no multus HelmChartProxy %s/%s when addons.cni.multus is unset, got err=%v",
		workloadCluster.Namespace,
		hcpName,
		err,
	)

	workloadClusterClient := clusterProxy.GetWorkloadCluster(
		ctx, workloadCluster.Namespace, workloadCluster.Name,
	).GetClient()
	err = workloadClusterClient.Get(
		ctx,
		types.NamespacedName{
			Name:      multusName,
			Namespace: metav1.NamespaceSystem,
		},
		&appsv1.DaemonSet{},
	)
	Expect(apierrors.IsNotFound(err)).To(
		BeTrue(),
		"expected no kube-system/multus DaemonSet when addons.cni.multus is unset, got err=%v",
		err,
	)
}

type waitForMultusToBeReadyInWorkloadClusterInput struct {
	strategy             v1alpha1.AddonStrategy
	workloadCluster      *clusterv1.Cluster
	clusterProxy         framework.ClusterProxy
	daemonSetIntervals   []interface{}
	helmReleaseIntervals []interface{}
}

func waitForMultusToBeReadyInWorkloadCluster(
	ctx context.Context,
	input waitForMultusToBeReadyInWorkloadClusterInput, //nolint:gocritic // This hugeParam is OK in tests.
) {
	switch input.strategy {
	case v1alpha1.AddonStrategyHelmAddon:
		WaitForHelmReleaseProxyReadyForCluster(
			ctx,
			WaitForHelmReleaseProxyReadyForClusterInput{
				GetLister:       input.clusterProxy.GetClient(),
				Cluster:         input.workloadCluster,
				HelmReleaseName: multusName,
			},
			input.helmReleaseIntervals...,
		)
	default:
		Fail(
			fmt.Sprintf(
				"Do not know how to wait for Multus using strategy %s to be ready",
				input.strategy,
			),
		)
	}

	workloadClusterClient := input.clusterProxy.GetWorkloadCluster(
		ctx, input.workloadCluster.Namespace, input.workloadCluster.Name,
	).GetClient()

	WaitForDaemonSetsAvailable(ctx, WaitForDaemonSetsAvailableInput{
		Getter: workloadClusterClient,
		DaemonSet: &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      multusName,
				Namespace: metav1.NamespaceSystem,
			},
		},
	}, input.daemonSetIntervals...)
}

type waitForCalicoToBeReadyInWorkloadClusterInput struct {
	strategy                    v1alpha1.AddonStrategy
	workloadCluster             *clusterv1.Cluster
	clusterProxy                framework.ClusterProxy
	deploymentIntervals         []interface{}
	daemonSetIntervals          []interface{}
	helmReleaseIntervals        []interface{}
	clusterResourceSetIntervals []interface{}
}

func waitForCalicoToBeReadyInWorkloadCluster(
	ctx context.Context,
	input waitForCalicoToBeReadyInWorkloadClusterInput, //nolint:gocritic // This hugeParam is OK in tests.
) {
	switch input.strategy {
	case v1alpha1.AddonStrategyClusterResourceSet:
		crs := &crsv1.ClusterResourceSet{}
		Expect(input.clusterProxy.GetClient().Get(
			ctx,
			types.NamespacedName{
				Name:      "calico-cni-installation-" + input.workloadCluster.Name,
				Namespace: input.workloadCluster.Namespace,
			},
			crs,
		)).To(Succeed())

		framework.WaitForClusterResourceSetToApplyResources(
			ctx,
			framework.WaitForClusterResourceSetToApplyResourcesInput{
				ClusterResourceSet: crs,
				ClusterProxy:       input.clusterProxy,
				Cluster:            input.workloadCluster,
			},
			input.clusterResourceSetIntervals...,
		)
	case v1alpha1.AddonStrategyHelmAddon:
		WaitForHelmReleaseProxyReadyForCluster(
			ctx,
			WaitForHelmReleaseProxyReadyForClusterInput{
				GetLister:       input.clusterProxy.GetClient(),
				Cluster:         input.workloadCluster,
				HelmReleaseName: tigeraOperatorName,
			},
			input.helmReleaseIntervals...,
		)
	default:
		Fail(
			fmt.Sprintf(
				"Do not know how to wait for Calico using strategy %s to be ready",
				input.strategy,
			),
		)
	}

	workloadClusterClient := input.clusterProxy.GetWorkloadCluster(
		ctx, input.workloadCluster.Namespace, input.workloadCluster.Name,
	).GetClient()

	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      tigeraOperatorName,
				Namespace: tigeraOperatorName,
			},
		},
	}, input.deploymentIntervals...)
	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "calico-typha",
				Namespace: calicoSystemNamespace,
			},
		},
	}, input.deploymentIntervals...)
	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "calico-kube-controllers",
				Namespace: calicoSystemNamespace,
			},
		},
	}, input.deploymentIntervals...)
	WaitForDaemonSetsAvailable(ctx, WaitForDaemonSetsAvailableInput{
		Getter: workloadClusterClient,
		DaemonSet: &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "calico-node",
				Namespace: calicoSystemNamespace,
			},
		},
	}, input.daemonSetIntervals...)
	WaitForDaemonSetsAvailable(ctx, WaitForDaemonSetsAvailableInput{
		Getter: workloadClusterClient,
		DaemonSet: &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "csi-node-driver",
				Namespace: calicoSystemNamespace,
			},
		},
	}, input.daemonSetIntervals...)
	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "calico-apiserver",
				Namespace: "calico-apiserver",
			},
		},
	}, input.deploymentIntervals...)
}

type waitForCiliumToBeReadyInWorkloadClusterInput struct {
	strategy                    v1alpha1.AddonStrategy
	workloadCluster             *clusterv1.Cluster
	clusterProxy                framework.ClusterProxy
	deploymentIntervals         []interface{}
	daemonSetIntervals          []interface{}
	helmReleaseIntervals        []interface{}
	clusterResourceSetIntervals []interface{}
}

func waitForCiliumToBeReadyInWorkloadCluster(
	ctx context.Context,
	input waitForCiliumToBeReadyInWorkloadClusterInput, //nolint:gocritic // This hugeParam is OK in tests.
) {
	expectedDeployments := []*appsv1.Deployment{{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cilium-operator",
			Namespace: metav1.NamespaceSystem,
		},
	}}

	switch input.strategy {
	case v1alpha1.AddonStrategyClusterResourceSet:
		crs := &crsv1.ClusterResourceSet{}
		Expect(input.clusterProxy.GetClient().Get(
			ctx,
			types.NamespacedName{
				Name:      "cilium-cni-installation-" + input.workloadCluster.Name,
				Namespace: input.workloadCluster.Namespace,
			},
			crs,
		)).To(Succeed())

		framework.WaitForClusterResourceSetToApplyResources(
			ctx,
			framework.WaitForClusterResourceSetToApplyResourcesInput{
				ClusterResourceSet: crs,
				ClusterProxy:       input.clusterProxy,
				Cluster:            input.workloadCluster,
			},
			input.clusterResourceSetIntervals...,
		)
	case v1alpha1.AddonStrategyHelmAddon:
		WaitForHelmReleaseProxyReadyForCluster(
			ctx,
			WaitForHelmReleaseProxyReadyForClusterInput{
				GetLister:       input.clusterProxy.GetClient(),
				Cluster:         input.workloadCluster,
				HelmReleaseName: "cilium",
			},
			input.helmReleaseIntervals...,
		)

		// Hubble relay is also deployed as part of the Cilium Helm chart when deplying via
		// CAAPH.
		expectedDeployments = append(expectedDeployments, &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "hubble-relay",
				Namespace: metav1.NamespaceSystem,
			},
		})
	default:
		Fail(
			fmt.Sprintf(
				"Do not know how to wait for Cilium using strategy %s to be ready",
				input.strategy,
			),
		)
	}

	workloadClusterClient := input.clusterProxy.GetWorkloadCluster(
		ctx, input.workloadCluster.Namespace, input.workloadCluster.Name,
	).GetClient()

	WaitForDaemonSetsAvailable(ctx, WaitForDaemonSetsAvailableInput{
		Getter: workloadClusterClient,
		DaemonSet: &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "cilium",
				Namespace: metav1.NamespaceSystem,
			},
		},
	}, input.daemonSetIntervals...)

	for _, deployment := range expectedDeployments {
		WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
			Getter:     workloadClusterClient,
			Deployment: deployment,
		}, input.deploymentIntervals...)
	}
}

type waitForFlowToBeReadyInWorkloadClusterInput struct {
	strategy                    v1alpha1.AddonStrategy
	workloadCluster             *clusterv1.Cluster
	clusterProxy                framework.ClusterProxy
	deploymentIntervals         []interface{}
	daemonSetIntervals          []interface{}
	statefulSetIntervals        []interface{}
	helmReleaseIntervals        []interface{}
	clusterResourceSetIntervals []interface{}
}

func waitForFlowToBeReadyInWorkloadCluster(
	ctx context.Context,
	input waitForFlowToBeReadyInWorkloadClusterInput, //nolint:gocritic // This hugeParam is OK in tests.
) {
	switch input.strategy {
	case v1alpha1.AddonStrategyHelmAddon:
		WaitForHelmReleaseProxyReadyForCluster(
			ctx,
			WaitForHelmReleaseProxyReadyForClusterInput{
				GetLister:       input.clusterProxy.GetClient(),
				Cluster:         input.workloadCluster,
				HelmReleaseName: "flow-cni",
			},
			input.helmReleaseIntervals...,
		)
	default:
		Fail(
			fmt.Sprintf(
				"Do not know how to wait for Flow using strategy %s to be ready",
				input.strategy,
			),
		)
	}

	workloadClusterClient := input.clusterProxy.GetWorkloadCluster(
		ctx, input.workloadCluster.Namespace, input.workloadCluster.Name,
	).GetClient()

	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "flow-cni",
				Namespace: flowCNISystemNamespace,
			},
		},
	}, input.deploymentIntervals...)
	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "flow-cni-flow-processor",
				Namespace: "flow-cns-system",
			},
		},
	}, input.deploymentIntervals...)
	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ovnkube-db",
				Namespace: ovnKubernetesNamespace,
			},
		},
	}, input.deploymentIntervals...)
	WaitForDeploymentsAvailable(ctx, framework.WaitForDeploymentsAvailableInput{
		Getter: workloadClusterClient,
		Deployment: &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ovnkube-master",
				Namespace: ovnKubernetesNamespace,
			},
		},
	}, input.deploymentIntervals...)
	WaitForStatefulSetsAvailable(ctx, WaitForStatefulSetAvailableInput{
		Getter: workloadClusterClient,
		StatefulSet: &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "flow-cni-nats",
				Namespace: flowCNISystemNamespace,
			},
		},
	}, input.statefulSetIntervals...)
	WaitForDaemonSetsAvailable(ctx, WaitForDaemonSetsAvailableInput{
		Getter: workloadClusterClient,
		DaemonSet: &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "flow-cni-conntrack-collector",
				Namespace: flowCNISystemNamespace,
			},
		},
	}, input.daemonSetIntervals...)
	WaitForDaemonSetsAvailable(ctx, WaitForDaemonSetsAvailableInput{
		Getter: workloadClusterClient,
		DaemonSet: &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ovnkube-node",
				Namespace: ovnKubernetesNamespace,
			},
		},
	}, input.daemonSetIntervals...)
	WaitForDaemonSetsAvailable(ctx, WaitForDaemonSetsAvailableInput{
		Getter: workloadClusterClient,
		DaemonSet: &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ovs-node",
				Namespace: ovnKubernetesNamespace,
			},
		},
	}, input.daemonSetIntervals...)
}
