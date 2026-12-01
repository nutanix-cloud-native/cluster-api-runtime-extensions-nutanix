// Copyright 2025 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nutanix

import (
	"context"
	"slices"

	"github.com/go-logr/logr"
	types "k8s.io/apimachinery/pkg/types"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"

	carenv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/webhook/preflight"
)

var Checker = &nutanixChecker{
	configurationCheckFactory:                  newConfigurationCheck,
	credentialsCheckFactory:                    newCredentialsCheck,
	prismCentralVersionCheckFactory:            newPrismCentralVersionCheck,
	failureDomainCheckFactory:                  newFailureDomainChecks,
	vmImageChecksFactory:                       newVMImageChecks,
	vmImageKubernetesVersionChecksFactory:      newVMImageKubernetesVersionChecks,
	cidrValidationChecksFactory:                newCIDRValidationChecks,
	storageContainerChecksFactory:              newStorageContainerChecks,
	controlPlaneEndpointChecksFactory:          newControlPlaneEndpointChecks,
	metroChecksFactory:                         newMetroChecks,
	flowNetworkSecurityDSRToSNATCheckerFactory: newFlowNetworkSecurityDSRToSNATChecker,
  filesNFSv4ChecksFactory:                    newFilesNFSv4Checks,
}

type nutanixChecker struct {
	configurationCheckFactory func(
		cd *checkDependencies,
	) preflight.Check

	credentialsCheckFactory func(
		ctx context.Context,
		nclientFactory func(
			credentials prismgoclient.Credentials,
			clusterNamespacedName types.NamespacedName,
			additionalTrustBundlePEM string,
		) (client, error),
		cd *checkDependencies,
	) preflight.Check

	prismCentralVersionCheckFactory func(
		ctx context.Context,
		cd *checkDependencies,
	) preflight.Check

	failureDomainCheckFactory func(
		cd *checkDependencies,
	) []preflight.Check

	vmImageChecksFactory func(
		cd *checkDependencies,
	) []preflight.Check

	vmImageKubernetesVersionChecksFactory func(
		cd *checkDependencies,
	) []preflight.Check

	cidrValidationChecksFactory func(
		cd *checkDependencies,
	) []preflight.Check

	storageContainerChecksFactory func(
		cd *checkDependencies,
	) []preflight.Check

	controlPlaneEndpointChecksFactory func(
		cd *checkDependencies,
	) []preflight.Check

	metroChecksFactory func(
		cd *checkDependencies,
	) []preflight.Check

	filesNFSv4ChecksFactory func(
		cd *checkDependencies,
	) []preflight.Check
	flowNetworkSecurityDSRToSNATCheckerFactory func(
		cd *checkDependencies,
	) []preflight.Check
}

type checkDependencies struct {
	kclient    ctrlclient.Client
	cluster    *clusterv1.Cluster
	oldCluster *clusterv1.Cluster

	nutanixClusterConfigSpec                           *carenv1.NutanixClusterConfigSpec
	nutanixWorkerNodeConfigSpecByMachineDeploymentName map[string]*carenv1.NutanixWorkerNodeConfigSpec
	failureDomainByMachineDeploymentName               map[string]string

	nclient   client
	pcVersion string
	// TODO: Remove pcCredentials once prism-go-client's converged client supports the Files API;
	// the PC fallback path in the Files NFSv4 check should then use nclient directly.
	pcCredentials *prismgoclient.Credentials
	log           logr.Logger
}

func (n *nutanixChecker) Init(
	ctx context.Context,
	kclient ctrlclient.Client,
	cluster *clusterv1.Cluster,
	oldCluster *clusterv1.Cluster,
) []preflight.Check {
	cd := &checkDependencies{
		kclient:    kclient,
		cluster:    cluster,
		oldCluster: oldCluster,
		log:        ctrl.LoggerFrom(ctx).WithName("preflight/nutanix"),
		pcVersion:  "",
	}

	checks := []preflight.Check{
		// The configuration check must run first, because it initializes data used by all other checks,
		// and the credentials check second, because it initializes the Nutanix clients used by other checks.
		n.configurationCheckFactory(cd),
		n.credentialsCheckFactory(
			ctx,
			newClient,
			cd,
		),
		n.prismCentralVersionCheckFactory(ctx, cd),
	}

	checks = slices.Concat(
		checks,
		n.failureDomainCheckFactory(cd),
		n.vmImageChecksFactory(cd),
		n.vmImageKubernetesVersionChecksFactory(cd),
		n.cidrValidationChecksFactory(cd),
		n.storageContainerChecksFactory(cd),
		n.controlPlaneEndpointChecksFactory(cd),
		n.metroChecksFactory(cd),
		n.filesNFSv4ChecksFactory(cd),
		n.flowNetworkSecurityDSRToSNATCheckerFactory(cd),
	)

	return checks
}
