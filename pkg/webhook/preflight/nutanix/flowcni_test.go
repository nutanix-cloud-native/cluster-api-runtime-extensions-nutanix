// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nutanix

import (
	"context"
	"errors"
	"strings"
	"testing"

	networkingcommonapi "github.com/nutanix/ntnx-api-golang-clients/networking-go-client/v4/models/common/v1/config"
	netv4 "github.com/nutanix/ntnx-api-golang-clients/networking-go-client/v4/models/networking/v4/config"
	vmmv4 "github.com/nutanix/ntnx-api-golang-clients/vmm-go-client/v4/models/vmm/v4/content"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	capxv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/github.com/nutanix-cloud-native/cluster-api-provider-nutanix/api/v1beta1"
	carenv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/webhook/preflight"
)

func TestIsRockyGuestOS(t *testing.T) {
	t.Parallel()

	assert.True(t, isRockyGuestOS("rocky-9.6"))
	assert.True(t, isRockyGuestOS("ROCKY-9.8"))
	assert.True(t, isRockyGuestOS("rockylinux-9"))
	assert.True(t, isRockyGuestOS("nkp-rocky-9.6-release-1.33.1"))
	assert.False(t, isRockyGuestOS("rhel-9.4"))
	assert.False(t, isRockyGuestOS("ubuntu-22.04"))
	assert.False(t, isRockyGuestOS(""))
}

func TestNewFlowCNISupportChecks(t *testing.T) {
	t.Parallel()

	flowCluster := clusterWithCNI(`{"addons":{"cni":{"provider":"Flow"}}}`)
	ready := &checkDependencies{
		cluster:   flowCluster,
		nclient:   &clientWrapper{},
		pcVersion: "7.5",
	}

	tests := []struct {
		name          string
		cd            *checkDependencies
		wantChecks    int
		wantErrorPart string
	}{
		{name: "nil dependencies", cd: nil},
		{name: "missing client", cd: &checkDependencies{cluster: flowCluster, pcVersion: "7.5"}},
		{name: "missing prism central version", cd: &checkDependencies{cluster: flowCluster, nclient: &clientWrapper{}}},
		{name: "cilium provider", cd: &checkDependencies{
			cluster:   clusterWithCNI(`{"addons":{"cni":{"provider":"Cilium"}}}`),
			nclient:   &clientWrapper{},
			pcVersion: "7.5",
		}},
		{name: "cni omitted", cd: &checkDependencies{
			cluster:   clusterWithCNI(`{"addons":{}}`),
			nclient:   &clientWrapper{},
			pcVersion: "7.5",
		}},
		{name: "flow provider", cd: ready, wantChecks: 1},
		{
			name: "cni provider cannot be read",
			cd: &checkDependencies{
				cluster:   clusterWithCNI(`{"addons":{"cni":{"provider":1}}}`),
				nclient:   &clientWrapper{},
				pcVersion: "7.5",
			},
			wantChecks:    1,
			wantErrorPart: "failed to determine the CNI provider",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			checks := newFlowCNISupportChecks(tt.cd)
			require.Len(t, checks, tt.wantChecks)
			if tt.wantChecks == 0 {
				return
			}
			assert.Equal(t, flowCNISupportCheckName, checks[0].Name())
			if tt.wantErrorPart == "" {
				_, ok := checks[0].(*flowCNISupportCheck)
				assert.True(t, ok)
				return
			}
			got := checks[0].Run(t.Context())
			assert.False(t, got.Allowed)
			assert.True(t, got.InternalError)
			require.Len(t, got.Causes, 1)
			assert.Contains(t, got.Causes[0].Message, tt.wantErrorPart)
		})
	}
}

func TestFlowCNISupportCheck(t *testing.T) {
	t.Parallel()

	subnet := subnetByUUID("subnet-1")
	tests := []struct {
		name         string
		cd           *checkDependencies
		wantAllowed  bool
		wantInternal bool
		wantCauses   []string
	}{
		{
			name: "rocky image lookup and nutanix ipam",
			cd: flowCheckDeps(
				machineDetails("rocky-9.6", subnet),
				nil,
				ipamSubnetClient(true),
			),
			wantAllowed: true,
		},
		{
			name: "rockylinux image lookup",
			cd: flowCheckDeps(
				machineDetails("rockylinux-9", subnet),
				nil,
				ipamSubnetClient(true),
			),
			wantAllowed: true,
		},
		{
			name: "stretched metro control plane rejects flow",
			cd: flowMetroCheckDeps(
				[]string{"NutanixMetro/metro-1"},
				"",
				machineDetails("rocky-9.6", subnet),
				ipamSubnetClient(true),
			),
			wantCauses: []string{
				"not supported on a stretched Kubernetes cluster on an AHV Metro",
				"Choose Cilium or Calico",
			},
		},
		{
			name: "stretched metro site worker rejects flow",
			cd: flowMetroCheckDeps(
				nil,
				"NutanixMetroSite/site-a",
				machineDetails("rocky-9.6", subnet),
				ipamSubnetClient(true),
			),
			wantCauses: []string{
				"not supported on a stretched Kubernetes cluster on an AHV Metro",
			},
		},
		{
			name: "rhel image lookup",
			cd: flowCheckDeps(
				machineDetails("rhel-9.4", subnet),
				nil,
				ipamSubnetClient(true),
			),
			wantCauses: []string{
				`imageLookup.baseOS to "rhel-9.4"`,
				"Choose a Rocky Linux VM image.",
			},
		},
		{
			name: "rocky prism image",
			cd: flowCheckDeps(
				imageMachineDetails("image-1", subnet),
				nil,
				flowImageAndSubnetClient("nkp-rocky-9.6-release-1.33.1", true),
			),
			wantAllowed: true,
		},
		{
			name: "rhel prism image",
			cd: flowCheckDeps(
				imageMachineDetails("image-1", subnet),
				nil,
				flowImageAndSubnetClient("nkp-rhel-9.4-release-1.33.1", true),
			),
			wantCauses: []string{
				`uses VM image "nkp-rhel-9.4-release-1.33.1"`,
			},
		},
		{
			name:         "image lookup failure",
			cd:           flowCheckDeps(imageMachineDetails("image-1", subnet), nil, imageErrorClient()),
			wantInternal: true,
			wantCauses:   []string{"temporary error"},
		},
		{
			name: "external ipam",
			cd: flowCheckDeps(
				machineDetails("rocky-9.6", subnet),
				nil,
				ipamSubnetClient(false),
			),
			wantCauses: []string{
				`Subnet "subnet-1" has no Nutanix IPv4 configuration`,
				"Choose a subnet that uses Nutanix IPAM.",
			},
		},
		{
			name: "worker guest os and control plane ipam both fail",
			cd: flowCheckDeps(
				machineDetails("rocky-9.7", subnet),
				map[string]*carenv1.NutanixWorkerNodeConfigSpec{
					"md-0": {
						Nutanix: &carenv1.NutanixWorkerNodeSpec{
							MachineDetails: machineDetails("rhel-8.10", subnet),
						},
					},
				},
				ipamSubnetClient(false),
			),
			wantCauses: []string{
				`Worker MachineDeployment "md-0"`,
				`imageLookup.baseOS to "rhel-8.10"`,
				"has no Nutanix IPv4 configuration",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := (&flowCNISupportCheck{cd: tt.cd}).Run(t.Context())
			assert.Equal(t, tt.wantAllowed, got.Allowed)
			assert.Equal(t, tt.wantInternal, got.InternalError)
			assertFlowCauses(t, got, tt.wantCauses)
		})
	}
}

func TestFlowCNISupportFailureDomainSubnet(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, capxv1.AddToScheme(scheme))

	fd := &capxv1.NutanixFailureDomain{
		ObjectMeta: metav1.ObjectMeta{Name: "fd-1", Namespace: "default"},
		Spec: capxv1.NutanixFailureDomainSpec{
			PrismElementCluster: capxv1.NutanixResourceIdentifier{
				Type: capxv1.NutanixIdentifierUUID,
				UUID: new("pe-1"),
			},
			Subnets: []capxv1.NutanixResourceIdentifier{subnetByUUID("fd-subnet")},
		},
	}
	cd := flowCheckDeps(
		carenv1.NutanixMachineDetails{
			ImageLookup: &capxv1.NutanixImageLookup{BaseOS: "rocky-9.6"},
		},
		nil,
		ipamSubnetClient(false),
	)
	cd.kclient = fake.NewClientBuilder().WithScheme(scheme).WithObjects(fd).Build()
	cd.nutanixClusterConfigSpec.ControlPlane.Nutanix.FailureDomains = []string{"fd-1"}
	cd.cluster.Namespace = "default"

	got := (&flowCNISupportCheck{cd: cd}).Run(t.Context())
	assert.False(t, got.Allowed)
	require.Len(t, got.Causes, 1)
	assert.Contains(t, got.Causes[0].Message, `Subnet "fd-subnet" has no Nutanix IPv4 configuration`)
	assert.Equal(t, cpFailureDomainsField, got.Causes[0].Field)
}

func clusterWithCNI(clusterConfig string) *clusterv1.Cluster {
	return &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "workload", Namespace: "default"},
		Spec: clusterv1.ClusterSpec{
			Topology: clusterv1.Topology{
				Variables: []clusterv1.ClusterVariable{{
					Name:  carenv1.ClusterConfigVariableName,
					Value: apiextensionsv1.JSON{Raw: []byte(clusterConfig)},
				}},
			},
		},
	}
}

func flowCheckDeps(
	controlPlane carenv1.NutanixMachineDetails,
	workers map[string]*carenv1.NutanixWorkerNodeConfigSpec,
	nclient client,
) *checkDependencies {
	return &checkDependencies{
		cluster:   clusterWithCNI(`{"addons":{"cni":{"provider":"Flow"}}}`),
		nclient:   nclient,
		pcVersion: "7.5",
		nutanixClusterConfigSpec: &carenv1.NutanixClusterConfigSpec{
			ControlPlane: &carenv1.NutanixControlPlaneSpec{
				Nutanix: &carenv1.NutanixControlPlaneNodeSpec{
					MachineDetails: controlPlane,
				},
			},
		},
		nutanixWorkerNodeConfigSpecByMachineDeploymentName: workers,
	}
}

func flowMetroCheckDeps(
	controlPlaneFailureDomains []string,
	workerFailureDomain string,
	controlPlane carenv1.NutanixMachineDetails,
	nclient client,
) *checkDependencies {
	cd := flowCheckDeps(controlPlane, nil, nclient)
	if len(controlPlaneFailureDomains) > 0 {
		cd.nutanixClusterConfigSpec.ControlPlane.Nutanix.FailureDomains = controlPlaneFailureDomains
	}
	if workerFailureDomain != "" {
		cd.cluster.Spec.Topology.Workers.MachineDeployments = []clusterv1.MachineDeploymentTopology{{
			Name:          "md-0",
			FailureDomain: workerFailureDomain,
		}}
	}
	return cd
}

func machineDetails(baseOS string, subnet capxv1.NutanixResourceIdentifier) carenv1.NutanixMachineDetails {
	return carenv1.NutanixMachineDetails{
		ImageLookup: &capxv1.NutanixImageLookup{BaseOS: baseOS},
		Subnets:     []capxv1.NutanixResourceIdentifier{subnet},
	}
}

func imageMachineDetails(imageUUID string, subnet capxv1.NutanixResourceIdentifier) carenv1.NutanixMachineDetails {
	return carenv1.NutanixMachineDetails{
		Image: &capxv1.NutanixResourceIdentifier{
			Type: capxv1.NutanixIdentifierUUID,
			UUID: new(imageUUID),
		},
		Subnets: []capxv1.NutanixResourceIdentifier{subnet},
	}
}

func subnetByUUID(id string) capxv1.NutanixResourceIdentifier {
	return capxv1.NutanixResourceIdentifier{
		Type: capxv1.NutanixIdentifierUUID,
		UUID: new(id),
	}
}

func ipamSubnetClient(nutanixIPAM bool) *clientWrapper {
	return &clientWrapper{
		GetSubnetByIdFunc: func(_ context.Context, uuid *string, _ ...map[string]any) (*netv4.GetSubnetApiResponse, error) {
			return subnetResponse(uuid, nutanixIPAM)
		},
	}
}

func flowImageAndSubnetClient(imageName string, nutanixIPAM bool) *clientWrapper {
	return &clientWrapper{
		GetImageByIdFunc: func(
			_ context.Context,
			uuid *string,
			_ ...map[string]any,
		) (*vmmv4.GetImageApiResponse, error) {
			resp := &vmmv4.GetImageApiResponse{}
			image := vmmv4.Image{
				ObjectType_: new("vmm.v4.content.Image"),
				ExtId:       uuid,
				Name:        new(imageName),
			}
			if err := resp.SetData(image); err != nil {
				return nil, err
			}
			return resp, nil
		},
		GetSubnetByIdFunc: func(
			_ context.Context,
			uuid *string,
			_ ...map[string]any,
		) (*netv4.GetSubnetApiResponse, error) {
			return subnetResponse(uuid, nutanixIPAM)
		},
	}
}

func imageErrorClient() *clientWrapper {
	return &clientWrapper{
		GetImageByIdFunc: func(
			context.Context,
			*string,
			...map[string]any,
		) (*vmmv4.GetImageApiResponse, error) {
			return nil, errors.New("api error")
		},
	}
}

func subnetResponse(uuid *string, nutanixIPAM bool) (*netv4.GetSubnetApiResponse, error) {
	name := ""
	if uuid != nil {
		name = *uuid
	}
	subnet := netv4.NewSubnet()
	subnet.ExtId = uuid
	subnet.Name = new(name)
	if nutanixIPAM {
		subnet.IpConfig = []netv4.IPConfig{{
			Ipv4: &netv4.IPv4Config{
				IpSubnet: &netv4.IPv4Subnet{
					Ip:           &networkingcommonapi.IPv4Address{Value: new("10.0.0.0")},
					PrefixLength: new(24),
				},
			},
		}}
	}
	resp := &netv4.GetSubnetApiResponse{
		ObjectType_: new("networking.v4.config.GetSubnetApiResponse"),
	}
	if err := resp.SetData(*subnet); err != nil {
		return nil, err
	}
	return resp, nil
}

func assertFlowCauses(t *testing.T, got preflight.CheckResult, parts []string) {
	t.Helper()
	if len(parts) == 0 {
		assert.Empty(t, got.Causes)
		return
	}
	require.NotEmpty(t, got.Causes)
	joined := make([]string, 0, len(got.Causes))
	for _, cause := range got.Causes {
		joined = append(joined, cause.Message)
	}
	message := strings.Join(joined, "\n")
	for _, part := range parts {
		assert.Contains(t, message, part)
	}
}
