// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package ccm

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
)

func TestCCMDispatch(t *testing.T) {
	t.Parallel()

	const (
		ns        = "ns"
		className = "test-class"
	)

	optInClass := clusterClass(ns, className, "vsphereclusterconfigvars-dv.cluster-api-runtime-extensions-nutanix")
	legacyClass := clusterClass(ns, className, "my-own-vars.example.com")

	tests := []struct {
		name        string
		cluster     *clusterv1.Cluster
		class       *clusterv1.ClusterClass
		wantVSphere bool
		wantNutanix bool
		wantAWS     bool
		wantError   bool
	}{
		{
			name: "vsphere class opts in",
			cluster: cluster(
				ns,
				"infrastructure.cluster.x-k8s.io",
				"VSphereCluster",
				`{"addons":{"ccm":{}},"vsphere":{"server":"vcenter.example.com"}}`,
			),
			class:       optInClass,
			wantVSphere: true,
		},
		{
			name: "legacy vsphere class with a string vsphere property",
			cluster: cluster(
				ns,
				"infrastructure.cluster.x-k8s.io",
				"VSphereCluster",
				`{"addons":{"ccm":{}},"vsphere":"x"}`,
			),
			class: legacyClass,
		},
		{
			name:    "vmware infrastructure group",
			cluster: cluster(ns, "vmware.infrastructure.cluster.x-k8s.io", "VSphereCluster", `{"addons":{"ccm":{}}}`),
			class:   optInClass,
		},
		{
			name:    "kind only contains vsphere",
			cluster: cluster(ns, "example.com", "MyvsphereThing", `{"addons":{"ccm":{}}}`),
			class:   optInClass,
		},
		{
			name: "nutanix ignores an incompatible vsphere value",
			cluster: cluster(
				ns,
				"infrastructure.cluster.x-k8s.io",
				"NutanixCluster",
				`{"addons":{"ccm":{}},"vsphere":"x"}`,
			),
			class:       optInClass,
			wantNutanix: true,
		},
		{
			name:    "aws dispatch is unchanged",
			cluster: cluster(ns, "infrastructure.cluster.x-k8s.io", "AWSCluster", `{"addons":{"ccm":{}}}`),
			class:   optInClass,
			wantAWS: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			vsphere := &fakeCCM{}
			nutanix := &fakeCCM{}
			aws := &fakeCCM{}
			objs := []client.Object{tt.cluster}
			if tt.class != nil {
				objs = append(objs, tt.class)
			}
			scheme := runtime.NewScheme()
			require.NoError(t, clusterv1.AddToScheme(scheme))
			handler := New(
				fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build(),
				map[string]CCMProvider{
					v1alpha1.CCMProviderVSphere: vsphere,
					v1alpha1.CCMProviderNutanix: nutanix,
					v1alpha1.CCMProviderAWS:     aws,
				},
			)

			resp := &runtimehooksv1.AfterControlPlaneInitializedResponse{}
			handler.AfterControlPlaneInitialized(
				context.Background(),
				&runtimehooksv1.AfterControlPlaneInitializedRequest{
					Cluster: *tt.cluster,
				},
				resp,
			)

			if tt.wantError {
				require.Equal(t, runtimehooksv1.ResponseStatusFailure, resp.Status)
			} else {
				require.NotEqual(t, runtimehooksv1.ResponseStatusFailure, resp.Status)
			}
			require.Equal(t, tt.wantVSphere, vsphere.called)
			require.Equal(t, tt.wantNutanix, nutanix.called)
			require.Equal(t, tt.wantAWS, aws.called)
		})
	}
}

func cluster(namespace, apiGroup, kind, clusterConfig string) *clusterv1.Cluster {
	return &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "c", Namespace: namespace},
		Spec: clusterv1.ClusterSpec{
			InfrastructureRef: clusterv1.ContractVersionedObjectReference{
				APIGroup: apiGroup,
				Kind:     kind,
				Name:     "infra",
			},
			Topology: clusterv1.Topology{
				ClassRef: clusterv1.ClusterClassRef{Name: "test-class"},
				Version:  "v1.35.3",
				Variables: []clusterv1.ClusterVariable{{
					Name:  v1alpha1.ClusterConfigVariableName,
					Value: apiextensionsv1.JSON{Raw: []byte(clusterConfig)},
				}},
			},
		},
	}
}

func clusterClass(namespace, name, discover string) *clusterv1.ClusterClass {
	return &clusterv1.ClusterClass{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: clusterv1.ClusterClassSpec{
			Patches: []clusterv1.ClusterClassPatch{{
				Name: "cluster-config",
				External: &clusterv1.ExternalPatchDefinition{
					DiscoverVariablesExtension: discover,
				},
			}},
		},
	}
}

type fakeCCM struct {
	called bool
}

func (f *fakeCCM) Apply(
	context.Context,
	*clusterv1.Cluster,
	*apivariables.ClusterConfigSpec,
	logr.Logger,
) error {
	f.called = true
	return nil
}
