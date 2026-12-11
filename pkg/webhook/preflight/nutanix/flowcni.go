// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nutanix

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	netv4 "github.com/nutanix/ntnx-api-golang-clients/networking-go-client/v4/models/networking/v4/config"
	vmmv4 "github.com/nutanix/ntnx-api-golang-clients/vmm-go-client/v4/models/vmm/v4/content"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	capxv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/github.com/nutanix-cloud-native/cluster-api-provider-nutanix/api/v1beta1"
	carenv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/webhook/preflight"
)

const (
	flowCNISupportCheckName = "NutanixFlowCNISupport"
	// flowCNIVersion is the Flow CNI release these guardrails describe.
	// Flow CNI 1.1.0 supports Rocky Linux guest images and Nutanix IPAM.
	// It is not qualified for stretched Kubernetes clusters on an AHV Metro.
	flowCNIVersion = "1.1.0"

	rockyGuestOSToken = "rocky"

	chooseRockyLinuxImage = "Choose a Rocky Linux VM image."
	chooseNutanixIPAM     = "Choose a subnet that uses Nutanix IPAM."
	chooseNonMetroCNI     = "Choose Cilium or Calico, or remove the Metro failure domain."
)

// flowCNISupportCheck allows Flow CNI when the cluster is not stretched on an AHV Metro,
// every node pool uses a Rocky Linux guest image, and every node subnet uses Nutanix IPAM.
type flowCNISupportCheck struct {
	cd *checkDependencies
}

func (c *flowCNISupportCheck) Name() string {
	return flowCNISupportCheckName
}

func (c *flowCNISupportCheck) Run(ctx context.Context) preflight.CheckResult {
	result := preflight.CheckResult{Allowed: true}
	if c == nil || c.cd == nil {
		return result
	}

	c.validateStretched(&result)
	if !result.Allowed {
		return result
	}

	c.validateGuestOS(ctx, &result)
	if result.InternalError {
		return result
	}
	c.validateNutanixIPAM(ctx, &result)
	return result
}

// flowCNISupportErrorCheck shares the Flow CNI support check name so the same skip annotation applies.
type flowCNISupportErrorCheck struct {
	err error
}

func (c *flowCNISupportErrorCheck) Name() string {
	return flowCNISupportCheckName
}

func (c *flowCNISupportErrorCheck) Run(context.Context) preflight.CheckResult {
	return preflight.CheckResult{
		Allowed:       false,
		InternalError: true,
		Causes: []preflight.Cause{{
			Message: c.err.Error(),
		}},
	}
}

func newFlowCNISupportChecks(cd *checkDependencies) []preflight.Check {
	if cd == nil || cd.cluster == nil || cd.nclient == nil || cd.pcVersion == "" {
		return nil
	}

	provider, err := getCNIProvider(cd.cluster)
	if err != nil {
		return []preflight.Check{
			&flowCNISupportErrorCheck{err: fmt.Errorf(
				"failed to determine the CNI provider, which is required to enforce Flow CNI %s support: %w",
				flowCNIVersion,
				err,
			)},
		}
	}
	if provider != carenv1.CNIProviderFlow {
		return nil
	}

	return []preflight.Check{&flowCNISupportCheck{cd: cd}}
}

func flowCNISupportRejection(detail string) string {
	return fmt.Sprintf(
		"Flow CNI %s supports Rocky Linux guest images and Nutanix IPAM. %s",
		flowCNIVersion,
		detail,
	)
}

func flowCNIStretchedRejection() string {
	return fmt.Sprintf(
		"Flow CNI %s is not supported on a stretched Kubernetes cluster on an AHV Metro. "+
			"Flow CNI has not been qualified with AHV Metro. %s",
		flowCNIVersion,
		chooseNonMetroCNI,
	)
}

func isRockyGuestOS(name string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(name)), rockyGuestOSToken)
}

func (c *flowCNISupportCheck) validateStretched(result *preflight.CheckResult) {
	forEachClusterFailureDomain(c.cd, func(fd, field string) {
		if !result.Allowed {
			return
		}
		if isNutanixMetroFailureDomain(fd) || isNutanixMetroSiteFailureDomain(fd) {
			failCheck(result, field, flowCNIStretchedRejection())
		}
	})
}

type flowNodePool struct {
	description    string
	machineDetails *carenv1.NutanixMachineDetails
	field          string
}

func (c *flowCNISupportCheck) validateGuestOS(ctx context.Context, result *preflight.CheckResult) {
	for _, pool := range flowNodePools(c.cd) {
		if result.InternalError {
			return
		}
		c.validatePoolGuestOS(ctx, result, pool)
	}
}

func (c *flowCNISupportCheck) validatePoolGuestOS(
	ctx context.Context,
	result *preflight.CheckResult,
	pool flowNodePool,
) {
	details := pool.machineDetails
	if details == nil || (details.ImageLookup == nil && details.Image == nil) {
		return
	}

	if details.ImageLookup != nil {
		baseOS := details.ImageLookup.BaseOS
		if !isRockyGuestOS(baseOS) {
			failCheck(result, pool.field+".imageLookup.baseOS", flowCNISupportRejection(fmt.Sprintf(
				"%s sets imageLookup.baseOS to %q. %s",
				pool.description,
				baseOS,
				chooseRockyLinuxImage,
			)))
		}
		return
	}

	images, err := getVMImages(ctx, c.cd.nclient, details.Image)
	if err != nil {
		failCheckInternal(result, pool.field+".image", flowCNISupportRejection(fmt.Sprintf(
			"Failed to get VM Image %q: %s. This is usually a temporary error. Please retry.",
			details.Image,
			err,
		)))
		return
	}

	validateFlowImageNames(result, pool, images)
}

func validateFlowImageNames(result *preflight.CheckResult, pool flowNodePool, images []vmmv4.Image) {
	field := pool.field + ".image"
	configured := pool.machineDetails.Image.String()
	switch len(images) {
	case 0:
		failCheck(result, field, flowCNISupportRejection(fmt.Sprintf(
			"%s VM image %q was not found in Prism Central. %s",
			pool.description,
			configured,
			chooseRockyLinuxImage,
		)))
	case 1:
		validateFlowImageName(result, pool, field, configured, &images[0])
	default:
		failCheck(result, field, flowCNISupportRejection(fmt.Sprintf(
			"Found %d VM Images matching %q. There must be exactly 1. %s",
			len(images),
			configured,
			chooseRockyLinuxImage,
		)))
	}
}

func validateFlowImageName(
	result *preflight.CheckResult,
	pool flowNodePool,
	field, configured string,
	image *vmmv4.Image,
) {
	if image.Name == nil || strings.TrimSpace(*image.Name) == "" {
		failCheck(result, field, flowCNISupportRejection(fmt.Sprintf(
			"%s VM image %q has no name in Prism Central, so its guest OS cannot be confirmed. %s",
			pool.description,
			configured,
			chooseRockyLinuxImage,
		)))
		return
	}
	name := strings.TrimSpace(*image.Name)
	if !isRockyGuestOS(name) {
		failCheck(result, field, flowCNISupportRejection(fmt.Sprintf(
			"%s uses VM image %q. %s",
			pool.description,
			name,
			chooseRockyLinuxImage,
		)))
	}
}

func (c *flowCNISupportCheck) validateNutanixIPAM(ctx context.Context, result *preflight.CheckResult) {
	subnets, err := c.flowSubnets(ctx)
	if err != nil {
		var configErr *flowSubnetConfigError
		if errors.As(err, &configErr) {
			message := flowCNISupportRejection(configErr.message)
			if configErr.internal {
				failCheckInternal(result, configErr.field, message)
				return
			}
			failCheck(result, configErr.field, message)
			return
		}
		failCheckInternal(result, "", flowCNISupportRejection(fmt.Sprintf(
			"Failed to read node subnets: %s. This is usually a temporary error. Please retry.",
			err,
		)))
		return
	}

	cache := map[string]subnetIPAMLookup{}
	for _, subnet := range subnets {
		if result.InternalError {
			return
		}
		c.validateSubnetIPAM(ctx, result, subnet, cache)
	}
}

type subnetIPAMLookup struct {
	displayName string
	nutanixIPAM bool
	userMessage string
	err         error
}

func (c *flowCNISupportCheck) validateSubnetIPAM(
	ctx context.Context,
	result *preflight.CheckResult,
	subnet nutanixSubnet,
	cache map[string]subnetIPAMLookup,
) {
	key := flowSubnetCacheKey(subnet)
	lookup, ok := cache[key]
	if !ok {
		lookup = lookupFlowSubnetIPAM(ctx, c.cd.nclient, subnet)
		cache[key] = lookup
	}
	if lookup.err != nil {
		failCheckInternal(result, subnet.field, flowCNISupportRejection(fmt.Sprintf(
			"Failed to get subnet %q: %s. This is usually a temporary error. Please retry.",
			subnetIdentifierForMessage(subnet.id),
			lookup.err,
		)))
		return
	}
	if lookup.userMessage != "" {
		failCheck(result, subnet.field, flowCNISupportRejection(lookup.userMessage))
		return
	}
	if !lookup.nutanixIPAM {
		failCheck(result, subnet.field, flowCNISupportRejection(fmt.Sprintf(
			"Subnet %q has no Nutanix IPv4 configuration. %s",
			lookup.displayName,
			chooseNutanixIPAM,
		)))
	}
}

func lookupFlowSubnetIPAM(ctx context.Context, nclient client, subnet nutanixSubnet) subnetIPAMLookup {
	pcSubnets, err := getSubnets(ctx, nclient, &subnet.id)
	if err != nil {
		return subnetIPAMLookup{err: err}
	}

	label := subnetIdentifierForMessage(subnet.id)
	if len(pcSubnets) == 0 {
		return subnetIPAMLookup{displayName: label, userMessage: fmt.Sprintf(
			"Subnet %q was not found in Prism Central. %s",
			label,
			chooseNutanixIPAM,
		)}
	}
	if subnet.id.IsName() && len(pcSubnets) > 1 {
		pcSubnets = filterSubnetsByPECluster(ctx, nclient, pcSubnets, subnet.cluster)
		if len(pcSubnets) != 1 {
			return subnetIPAMLookup{displayName: label, userMessage: fmt.Sprintf(
				"Found %d subnets matching name %q. Identify the subnet by UUID. %s",
				len(pcSubnets),
				label,
				chooseNutanixIPAM,
			)}
		}
	}

	prefixes, err := extractIPv4PrefixesFromSubnet(&pcSubnets[0])
	if err != nil {
		return subnetIPAMLookup{err: err}
	}
	if name := strings.TrimSpace(prismSubnetName(&pcSubnets[0])); name != "" {
		label = name
	}
	return subnetIPAMLookup{
		displayName: label,
		nutanixIPAM: len(prefixes) > 0,
	}
}

func prismSubnetName(subnet *netv4.Subnet) string {
	if subnet == nil || subnet.Name == nil {
		return ""
	}
	return *subnet.Name
}

func flowSubnetCacheKey(subnet nutanixSubnet) string {
	clusterKey := ""
	if subnet.cluster != nil {
		clusterKey = subnetIdentifierKey(*subnet.cluster)
	}
	return subnetIdentifierKey(subnet.id) + "|" + clusterKey
}

type flowSubnetConfigError struct {
	message  string
	field    string
	internal bool
}

func (e *flowSubnetConfigError) Error() string {
	return e.message
}

func (c *flowCNISupportCheck) flowSubnets(ctx context.Context) ([]nutanixSubnet, error) {
	subnets := collectNutanixSubnets(c.cd)
	var collectErr error
	forEachClusterFailureDomain(c.cd, func(fd, field string) {
		if collectErr != nil {
			return
		}
		found, err := c.failureDomainSubnets(ctx, fd, field)
		if err != nil {
			collectErr = err
			return
		}
		subnets = append(subnets, found...)
	})
	return subnets, collectErr
}

func (c *flowCNISupportCheck) failureDomainSubnets(
	ctx context.Context,
	fd, field string,
) ([]nutanixSubnet, error) {
	if c.cd.kclient == nil {
		return nil, &flowSubnetConfigError{
			internal: true,
			field:    field,
			message: fmt.Sprintf(
				"kubernetes client is required to read subnets for failure domain %q",
				fd,
			),
		}
	}

	// validateStretched rejects Metro and MetroSite before IPAM runs, so fd is a
	// NutanixFailureDomain name rather than a Metro reference.
	return c.subnetsForFailureDomain(ctx, fd, field)
}

func (c *flowCNISupportCheck) subnetsForFailureDomain(
	ctx context.Context,
	name, field string,
) ([]nutanixSubnet, error) {
	fdObj := &capxv1.NutanixFailureDomain{}
	key := ctrlclient.ObjectKey{Name: name, Namespace: c.cd.cluster.Namespace}
	if err := c.cd.kclient.Get(ctx, key, fdObj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, &flowSubnetConfigError{
				field: field,
				message: fmt.Sprintf(
					"NutanixFailureDomain %q was not found in the management cluster. Create it and retry.",
					name,
				),
			}
		}
		return nil, &flowSubnetConfigError{
			internal: true,
			field:    field,
			message: fmt.Sprintf(
				"failed to get NutanixFailureDomain %q: %s",
				name,
				err,
			),
		}
	}

	pe := fdObj.Spec.PrismElementCluster
	subnets := make([]nutanixSubnet, 0, len(fdObj.Spec.Subnets))
	for _, subnetID := range fdObj.Spec.Subnets {
		peCopy := pe
		subnets = append(subnets, nutanixSubnet{
			id:      subnetID,
			field:   field,
			cluster: &peCopy,
		})
	}
	return subnets, nil
}

func flowNodePools(cd *checkDependencies) []flowNodePool {
	if cd == nil {
		return nil
	}

	pools := make([]flowNodePool, 0, 1+len(cd.nutanixWorkerNodeConfigSpecByMachineDeploymentName))
	if cd.nutanixClusterConfigSpec != nil &&
		cd.nutanixClusterConfigSpec.ControlPlane != nil &&
		cd.nutanixClusterConfigSpec.ControlPlane.Nutanix != nil {
		pools = append(pools, flowNodePool{
			description:    controlPlaneDescription,
			machineDetails: &cd.nutanixClusterConfigSpec.ControlPlane.Nutanix.MachineDetails,
			field:          controlPlaneMachineDetailsField,
		})
	}

	names := make([]string, 0, len(cd.nutanixWorkerNodeConfigSpecByMachineDeploymentName))
	for name := range cd.nutanixWorkerNodeConfigSpecByMachineDeploymentName {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, mdName := range names {
		worker := cd.nutanixWorkerNodeConfigSpecByMachineDeploymentName[mdName]
		if worker == nil || worker.Nutanix == nil {
			continue
		}
		pools = append(pools, flowNodePool{
			description:    fmt.Sprintf("Worker MachineDeployment %q", mdName),
			machineDetails: &worker.Nutanix.MachineDetails,
			field:          workerMachineDetailsField(mdName),
		})
	}
	return pools
}

func workerMachineDetailsField(mdName string) string {
	return fmt.Sprintf(
		"$.spec.topology.workers.machineDeployments[?@.name==%q]."+
			"variables[?@.name=%s].value.nutanix.machineDetails",
		mdName,
		carenv1.WorkerConfigVariableName,
	)
}
