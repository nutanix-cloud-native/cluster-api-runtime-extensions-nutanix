// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vsphere

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func secretScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	return scheme
}

func TestReconcileSecretDataReplacesExtraKeys(t *testing.T) {
	t.Parallel()

	key := types.NamespacedName{Namespace: defaultHelmReleaseNamespace, Name: cloudSecretName}
	c := fake.NewClientBuilder().WithScheme(secretScheme()).WithObjects(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			"server_0":   []byte("old"),
			"username_0": []byte("old"),
			"password_0": []byte("old"),
			"extra":      []byte("true"),
		},
	}).Build()

	want := cloudSecretData("vcenter.example.com", []byte("user"), []byte("pass"))
	require.NoError(t, reconcileSecretData(context.Background(), c, key, want))

	got := &corev1.Secret{}
	require.NoError(t, c.Get(context.Background(), key, got))
	require.Equal(t, want, got.Data)
}

func TestReconcileSecretDataCreatesMissingSecret(t *testing.T) {
	t.Parallel()

	c := fake.NewClientBuilder().WithScheme(secretScheme()).Build()
	key := types.NamespacedName{Namespace: defaultHelmReleaseNamespace, Name: cloudSecretName}
	want := cloudSecretData("vcenter.example.com", []byte("user"), []byte("pass"))
	require.NoError(t, reconcileSecretData(context.Background(), c, key, want))

	got := &corev1.Secret{}
	require.NoError(t, c.Get(context.Background(), key, got))
	require.Equal(t, want, got.Data)
	require.Equal(t, corev1.SecretTypeOpaque, got.Type)
}
