// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nutanix

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
	convergedv4 "github.com/nutanix-cloud-native/prism-go-client/converged/v4"
)

type fakeFilesNFSVersionGetter struct {
	version nfsVersion
	err     error
	calls   *int
}

func (f fakeFilesNFSVersionGetter) NFSVersion(_ context.Context) (nfsVersion, error) {
	if f.calls != nil {
		*f.calls++
	}
	return f.version, f.err
}

func filesStorageClass(name, fileServer string, mountOptions []string) *storagev1.StorageClass {
	return &storagev1.StorageClass{
		ObjectMeta:  metav1.ObjectMeta{Name: name},
		Provisioner: nutanixCSIProvisioner,
		Parameters: map[string]string{
			csiParameterKeyStorageType:   csiStorageTypeNutanixFiles,
			csiParameterKeyNFSServerName: fileServer,
		},
		MountOptions: mountOptions,
	}
}

func TestFilesNFSv4CheckRun(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	cluster := &clusterv1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "default"}}

	tests := []struct {
		name            string
		sc              *storagev1.StorageClass
		version         nfsVersion
		lookupErr       error
		wantAllowed     bool
		wantWarnings    int
		wantCauses      int
		wantGetterCalls int
	}{
		{
			name:            "explicit NFSv4 mount option skips lookup",
			sc:              filesStorageClass("files", "fs-1", []string{"nfsvers=4.1"}),
			wantAllowed:     true,
			wantGetterCalls: 0,
		},
		{
			name:            "NFSv4 allows update",
			sc:              filesStorageClass("files", "fs-1", nil),
			version:         nfsVersionV4,
			wantAllowed:     true,
			wantGetterCalls: 1,
		},
		{
			name:            "confirmed NFSv3 blocks update",
			sc:              filesStorageClass("files", "fs-1", nil),
			version:         nfsVersionV3,
			wantCauses:      1,
			wantGetterCalls: 1,
		},
		{
			name:            "lookup error warns and allows",
			sc:              filesStorageClass("files", "fs-1", nil),
			lookupErr:       errors.New("unreachable"),
			wantAllowed:     true,
			wantWarnings:    1,
			wantGetterCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			remoteClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tt.sc).Build()
			calls := 0
			check := &filesNFSv4Check{
				cluster:    cluster,
				oldCluster: cluster,
				kclient:    remoteClient,
				log:        logr.Discard(),
				nclient:    &clientWrapper{},
				clusterClientGetter: func(context.Context, string, ctrlclient.Client, ctrlclient.ObjectKey) (ctrlclient.Client, error) {
					return remoteClient, nil
				},
				nfsVersionGetterFactory: func(context.Context, ctrlclient.Client, *storagev1.StorageClass, fileServerRef, client) (filesNFSVersionGetter, error) {
					return fakeFilesNFSVersionGetter{version: tt.version, err: tt.lookupErr, calls: &calls}, nil
				},
			}

			result := check.Run(context.Background())
			assert.Equal(t, tt.wantAllowed, result.Allowed)
			assert.Len(t, result.Warnings, tt.wantWarnings)
			assert.Len(t, result.Causes, tt.wantCauses)
			assert.Equal(t, tt.wantGetterCalls, calls)
		})
	}
}

func TestNewFilesNFSVersionGetter(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	sc := filesStorageClass("files", "fs-1", nil)
	sc.Parameters[csiParameterKeyProvisionerSecretName] = "files-secret"
	sc.Parameters[csiParameterKeyProvisionerSecretNamespace] = "kube-system"
	remoteClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "files-secret", Namespace: "kube-system"},
		Data:       map[string][]byte{filesKeySecretDataKey: []byte("files.example.com:admin:password")},
	}).Build()

	t.Run("uses files-key credentials for direct lookup", func(t *testing.T) {
		var gotCredentials prismgoclient.Credentials
		getter, err := newFilesNFSVersionGetter(
			context.Background(),
			remoteClient,
			sc,
			fileServerRef{identifier: "fs-1"},
			&clientWrapper{},
			newFilesLookupCache(),
			func(credentials *prismgoclient.Credentials) (directFilesNFSVersionClient, error) {
				gotCredentials = *credentials
				return fakeDirectFilesClient{version: convergedv4.FilesNFSVersionV4}, nil
			},
		)
		require.NoError(t, err)
		version, err := getter.NFSVersion(context.Background())
		require.NoError(t, err)
		assert.Equal(t, nfsVersionV4, version)
		assert.Equal(t, "files.example.com:9440", gotCredentials.Endpoint)
		assert.Equal(t, "admin", gotCredentials.Username)
		assert.True(t, gotCredentials.Insecure)
	})

	t.Run("direct lookup returns when the context expires", func(t *testing.T) {
		unblock := make(chan struct{})
		defer close(unblock)
		getter, err := newFilesNFSVersionGetter(
			context.Background(),
			remoteClient,
			sc,
			fileServerRef{identifier: "fs-1"},
			&clientWrapper{},
			newFilesLookupCache(),
			func(*prismgoclient.Credentials) (directFilesNFSVersionClient, error) {
				return blockingDirectFilesClient{unblock: unblock}, nil
			},
		)
		require.NoError(t, err)

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		done := make(chan struct{})
		var (
			version   nfsVersion
			lookupErr error
		)
		go func() {
			defer close(done)
			version, lookupErr = getter.NFSVersion(ctx)
		}()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("NFSVersion did not return after the context expired")
		}
		require.ErrorIs(t, lookupErr, context.DeadlineExceeded)
		assert.Equal(t, nfsVersionUnknown, version)
	})

	t.Run("falls back through validated Prism Central client", func(t *testing.T) {
		pcCalls := 0
		var identifier string
		getter, err := newFilesNFSVersionGetter(
			context.Background(),
			fake.NewClientBuilder().WithScheme(scheme).Build(),
			filesStorageClass("files", "fs-1", nil),
			fileServerRef{identifier: "fs-1"},
			&clientWrapper{
				FilesNFSVersionFromPCFunc: func(_ context.Context, gotIdentifier string) (convergedv4.FilesNFSVersion, error) {
					pcCalls++
					identifier = gotIdentifier
					return convergedv4.FilesNFSVersionV3, nil
				},
			},
			newFilesLookupCache(),
			func(*prismgoclient.Credentials) (directFilesNFSVersionClient, error) {
				return nil, assert.AnError
			},
		)
		require.NoError(t, err)
		version, err := getter.NFSVersion(context.Background())
		require.NoError(t, err)
		assert.Equal(t, nfsVersionV3, version)
		assert.Equal(t, 1, pcCalls)
		assert.Equal(t, "fs-1", identifier)
	})

	t.Run("passes static mount endpoint to Prism Central", func(t *testing.T) {
		var identifier string
		getter, err := newFilesNFSVersionGetter(
			context.Background(),
			fake.NewClientBuilder().WithScheme(scheme).Build(),
			filesStorageClass("files", "unused", nil),
			fileServerRef{identifier: "10.15.98.173", isFQDN: true},
			&clientWrapper{
				FilesNFSVersionFromPCFunc: func(_ context.Context, gotIdentifier string) (convergedv4.FilesNFSVersion, error) {
					identifier = gotIdentifier
					return convergedv4.FilesNFSVersionV4, nil
				},
			},
			newFilesLookupCache(),
			newDirectFilesNFSVersionClient,
		)
		require.NoError(t, err)
		_, err = getter.NFSVersion(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "10.15.98.173", identifier)
	})

	t.Run("caches Prism Central fallback per file server", func(t *testing.T) {
		pcCalls := 0
		cache := newFilesLookupCache()
		pcClient := &clientWrapper{
			FilesNFSVersionFromPCFunc: func(context.Context, string) (convergedv4.FilesNFSVersion, error) {
				pcCalls++
				return convergedv4.FilesNFSVersionV4, nil
			},
		}
		remoteClient := fake.NewClientBuilder().WithScheme(scheme).Build()
		first, err := newFilesNFSVersionGetter(
			context.Background(), remoteClient, filesStorageClass("first", "fs-1", nil),
			fileServerRef{identifier: "fs-1"}, pcClient, cache, newDirectFilesNFSVersionClient,
		)
		require.NoError(t, err)
		second, err := newFilesNFSVersionGetter(
			context.Background(), remoteClient, filesStorageClass("second", "fs-1", nil),
			fileServerRef{identifier: "fs-1"}, pcClient, cache, newDirectFilesNFSVersionClient,
		)
		require.NoError(t, err)
		_, err = first.NFSVersion(context.Background())
		require.NoError(t, err)
		_, err = second.NFSVersion(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 1, pcCalls)
	})
}

type fakeDirectFilesClient struct {
	version convergedv4.FilesNFSVersion
	err     error
}

func (f fakeDirectFilesClient) FilesNFSVersion(context.Context) (convergedv4.FilesNFSVersion, error) {
	return f.version, f.err
}

// blockingDirectFilesClient ignores the context, like the Files SDK does.
type blockingDirectFilesClient struct {
	unblock <-chan struct{}
}

func (f blockingDirectFilesClient) FilesNFSVersion(context.Context) (convergedv4.FilesNFSVersion, error) {
	<-f.unblock
	return convergedv4.FilesNFSVersionV4, nil
}

func TestStorageClassPinsNFSv4(t *testing.T) {
	t.Parallel()
	assert.True(t, storageClassPinsNFSv4([]string{"vers=4"}))
	assert.True(t, storageClassPinsNFSv4([]string{"nfsvers=4.2"}))
	assert.False(t, storageClassPinsNFSv4([]string{"nfsvers=3"}))
}

func TestFileServerRefFromStorageClass(t *testing.T) {
	t.Parallel()
	sc := filesStorageClass("files", "fs-name", nil)
	sc.Parameters[csiParameterKeyNFSServer] = "files.example.com"
	ref, ok := fileServerRefFromStorageClass(sc)
	assert.True(t, ok)
	assert.Equal(t, fileServerRef{identifier: "fs-name"}, ref)
}
