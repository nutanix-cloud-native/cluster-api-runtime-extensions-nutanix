// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vspherecredentials

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRetryRejectsCompetingLiveClaim(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(clusterv1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := context.Background()

	class := &clusterv1.ClusterClass{
		ObjectMeta: metav1.ObjectMeta{Name: "vsphere", Namespace: "default"},
		Spec: clusterv1.ClusterClassSpec{
			Patches: []clusterv1.ClusterClassPatch{{
				Name: "cluster-config",
				External: &clusterv1.ExternalPatchDefinition{
					DiscoverVariablesExtension: "vsphereclusterconfigvars-dv.cluster-api-runtime-extensions-nutanix",
				},
			}},
		},
	}
	require.NoError(t, c.Create(ctx, class))

	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: "default"}}
	require.NoError(t, c.Create(ctx, secret))

	owner := claimCluster("owner", "owner-uid")
	rival := claimCluster("rival", "rival-uid")
	require.NoError(t, c.Create(ctx, owner))
	require.NoError(t, c.Create(ctx, rival))

	wrapper := &conflictClient{Client: c, conflicts: 1, rival: rival}
	err := run(ctx, New(wrapper, c), owner)
	require.ErrorContains(t, err, "Secret creds is claimed by Cluster rival")
	require.Equal(t, 0, wrapper.conflicts)

	current := &corev1.Secret{}
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "creds", Namespace: "default"}, current))
	require.Equal(t, "rival/rival-uid", current.Annotations[ClaimedByAnnotation])
}

func claimCluster(name, uid string) *clusterv1.Cluster {
	return &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
			UID:       types.UID(uid),
		},
		Spec: clusterv1.ClusterSpec{
			Topology: clusterv1.Topology{
				ClassRef: clusterv1.ClusterClassRef{Name: "vsphere"},
				Version:  "v1.35.3",
				Variables: []clusterv1.ClusterVariable{{
					Name: "clusterConfig",
					Value: apiextensionsv1.JSON{Raw: []byte(
						`{"vsphere":{"credentials":{"secretRef":{"name":"creds"}}}}`,
					)},
				}},
			},
		},
	}
}
