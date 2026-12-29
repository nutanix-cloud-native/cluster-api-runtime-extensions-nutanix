// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nutanix

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/types"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/remote"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
	convergedv4 "github.com/nutanix-cloud-native/prism-go-client/converged/v4"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/webhook/preflight"
)

const (
	nutanixCSIProvisioner = "csi.nutanix.com"

	csiParameterKeyStorageType                = "storageType"
	csiStorageTypeNutanixFiles                = "NutanixFiles"
	csiParameterKeyNFSServerName              = "nfsServerName"
	csiParameterKeyNFSServer                  = "nfsServer"
	csiParameterKeyProvisionerSecretName      = "csi.storage.k8s.io/provisioner-secret-name"      //nolint:gosec,lll // CSI parameter key, not a credential.
	csiParameterKeyProvisionerSecretNamespace = "csi.storage.k8s.io/provisioner-secret-namespace" //nolint:gosec,lll // CSI parameter key, not a credential.
	filesKeySecretDataKey                     = "files-key"
	defaultNutanixFilesAPIPort                = 9440
	filesNFSv4CheckTimeout                    = 30 * time.Second
	filesNFSv4SubCallTimeout                  = 5 * time.Second
)

type nfsVersion string

const (
	nfsVersionUnknown nfsVersion = "UNKNOWN"
	nfsVersionV3      nfsVersion = "NFSV3"
	nfsVersionV4      nfsVersion = "NFSV4"
	nfsVersionV3V4    nfsVersion = "NFSV3V4"
)

func (v nfsVersion) supportsNFSv4() bool {
	return v == nfsVersionV4 || v == nfsVersionV3V4
}

type filesNFSVersionGetter interface {
	NFSVersion(context.Context) (nfsVersion, error)
}

type directFilesNFSVersionClient interface {
	FilesNFSVersion(context.Context) (convergedv4.FilesNFSVersion, error)
}

type directFilesNFSVersionClientFactory func(*prismgoclient.Credentials) (directFilesNFSVersionClient, error)

func newDirectFilesNFSVersionClient(credentials *prismgoclient.Credentials) (directFilesNFSVersionClient, error) {
	return convergedv4.NewClient(*credentials)
}

type fileServerRef struct {
	identifier string
	isFQDN     bool
}

type filesNFSVersionGetterFactory func(
	context.Context,
	ctrlclient.Client,
	*storagev1.StorageClass,
	fileServerRef,
	client,
) (filesNFSVersionGetter, error)

type filesNFSv4Check struct {
	cluster                 *clusterv1.Cluster
	oldCluster              *clusterv1.Cluster
	kclient                 ctrlclient.Client
	log                     logr.Logger
	nclient                 client
	clusterClientGetter     remote.ClusterClientGetter
	nfsVersionGetterFactory filesNFSVersionGetterFactory
}

func (c *filesNFSv4Check) Name() string {
	return "NutanixFilesNFSv4"
}

func (c *filesNFSv4Check) Run(ctx context.Context) preflight.CheckResult {
	ctx, cancel := context.WithTimeout(ctx, filesNFSv4CheckTimeout)
	defer cancel()

	result := preflight.CheckResult{Allowed: true}
	if c.oldCluster == nil {
		return result
	}

	remoteClient, err := c.clusterClientGetter(ctx, "", c.kclient, ctrlclient.ObjectKeyFromObject(c.cluster))
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"Could not connect to the workload cluster to inspect StorageClasses (%s); skipping Nutanix Files NFSv4 preflight.",
			err,
		))
		return result
	}

	candidates, err := listNutanixFilesStorageClasses(ctx, remoteClient)
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"Could not list StorageClasses on the workload cluster (%s); skipping Nutanix Files NFSv4 preflight.",
			err,
		))
		return result
	}
	for i := range candidates {
		c.evaluateStorageClass(ctx, remoteClient, &candidates[i], &result)
	}
	return result
}

func (c *filesNFSv4Check) evaluateStorageClass(
	ctx context.Context,
	remoteClient ctrlclient.Client,
	sc *storagev1.StorageClass,
	result *preflight.CheckResult,
) {
	if storageClassPinsNFSv4(sc.MountOptions) {
		return
	}

	fsRef, ok := fileServerRefFromStorageClass(sc)
	if !ok {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"StorageClass %q specifies neither %q nor %q, so its Nutanix Files server cannot be identified; skipping its NFSv4 check.", //nolint:lll // Long format string.
			sc.Name,
			csiParameterKeyNFSServerName,
			csiParameterKeyNFSServer,
		))
		return
	}

	getter, err := c.nfsVersionGetterFactory(ctx, remoteClient, sc, fsRef, c.nclient)
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"Could not resolve credentials to check the NFS version of Nutanix Files server %q for StorageClass %q (%s); skipping its NFSv4 check.", //nolint:lll // Long format string.
			fsRef.identifier,
			sc.Name,
			err,
		))
		return
	}

	lookupCtx, cancel := context.WithTimeout(ctx, filesNFSv4SubCallTimeout)
	version, err := getter.NFSVersion(lookupCtx)
	cancel()
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"Could not determine the NFS version of Nutanix Files server %q for StorageClass %q (%s); skipping its NFSv4 check.",
			fsRef.identifier,
			sc.Name,
			err,
		))
		return
	}
	if version == nfsVersionUnknown {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"The NFS version of Nutanix Files server %q for StorageClass %q could not be determined (the Files API returned no usable value); skipping its NFSv4 check.", //nolint:lll // Long format string.
			fsRef.identifier,
			sc.Name,
		))
		return
	}
	if version.supportsNFSv4() {
		return
	}

	result.Allowed = false
	result.Causes = append(result.Causes, preflight.Cause{
		Message: fmt.Sprintf(
			"StorageClass %q uses Nutanix Files server %q which is configured for NFSv3 only. Cluster update requires NFSv4: either enable NFSv4 on the file server, or add `nfsvers=4.1` to the StorageClass `mountOptions`.", //nolint:lll // Long format string.
			sc.Name,
			fsRef.identifier,
		),
		Field: fmt.Sprintf("StorageClass/%s", sc.Name),
	})
}

func storageClassPinsNFSv4(mountOptions []string) bool {
	for _, option := range mountOptions {
		key, value, found := strings.Cut(strings.TrimSpace(option), "=")
		if found &&
			(strings.EqualFold(strings.TrimSpace(key), "nfsvers") || strings.EqualFold(strings.TrimSpace(key), "vers")) &&
			strings.HasPrefix(strings.TrimSpace(value), "4") {
			return true
		}
	}
	return false
}

func fileServerRefFromStorageClass(sc *storagev1.StorageClass) (fileServerRef, bool) {
	if name := strings.TrimSpace(sc.Parameters[csiParameterKeyNFSServerName]); name != "" {
		return fileServerRef{identifier: name}, true
	}
	if fqdn := strings.TrimSpace(sc.Parameters[csiParameterKeyNFSServer]); fqdn != "" {
		return fileServerRef{identifier: fqdn, isFQDN: true}, true
	}
	return fileServerRef{}, false
}

func listNutanixFilesStorageClasses(
	ctx context.Context,
	remoteClient ctrlclient.Client,
) ([]storagev1.StorageClass, error) {
	listCtx, cancel := context.WithTimeout(ctx, filesNFSv4SubCallTimeout)
	defer cancel()
	list := &storagev1.StorageClassList{}
	if err := remoteClient.List(listCtx, list); err != nil {
		return nil, err
	}

	candidates := make([]storagev1.StorageClass, 0, len(list.Items))
	for i := range list.Items {
		sc := list.Items[i]
		if sc.Provisioner == nutanixCSIProvisioner &&
			sc.Parameters[csiParameterKeyStorageType] == csiStorageTypeNutanixFiles {
			candidates = append(candidates, sc)
		}
	}
	return candidates, nil
}

func newFilesNFSv4Checks(cd *checkDependencies) []preflight.Check {
	if cd == nil || cd.cluster == nil || cd.kclient == nil || cd.nclient == nil || cd.pcVersion == "" {
		return nil
	}
	cache := newFilesLookupCache()
	return []preflight.Check{&filesNFSv4Check{
		cluster:             cd.cluster,
		oldCluster:          cd.oldCluster,
		kclient:             cd.kclient,
		log:                 cd.log,
		nclient:             cd.nclient,
		clusterClientGetter: remote.NewClusterClient,
		nfsVersionGetterFactory: func(ctx context.Context, remoteClient ctrlclient.Client, sc *storagev1.StorageClass, fsRef fileServerRef, nclient client) (filesNFSVersionGetter, error) { //nolint:lll // Long format string.
			return newFilesNFSVersionGetter(
				ctx,
				remoteClient,
				sc,
				fsRef,
				nclient,
				cache,
				newDirectFilesNFSVersionClient,
			)
		},
	}}
}

type filesLookupCache struct {
	versions map[string]nfsVersionEntry
}

type nfsVersionEntry struct {
	version nfsVersion
	err     error
}

func newFilesLookupCache() *filesLookupCache {
	return &filesLookupCache{versions: map[string]nfsVersionEntry{}}
}

func (c *filesLookupCache) lookup(
	ctx context.Context,
	key string,
	get func(context.Context) (nfsVersion, error),
) (nfsVersion, error) {
	if entry, ok := c.versions[key]; ok {
		return entry.version, entry.err
	}
	version, err := get(ctx)
	c.versions[key] = nfsVersionEntry{version: version, err: err}
	return version, err
}

type cachedFilesNFSVersionGetter struct {
	cache *filesLookupCache
	key   string
	get   func(context.Context) (nfsVersion, error)
}

func (g cachedFilesNFSVersionGetter) NFSVersion(ctx context.Context) (nfsVersion, error) {
	return g.cache.lookup(ctx, g.key, g.get)
}

func newFilesNFSVersionGetter(
	ctx context.Context,
	remoteClient ctrlclient.Client,
	sc *storagev1.StorageClass,
	fsRef fileServerRef,
	pcClient client,
	cache *filesLookupCache,
	newClient directFilesNFSVersionClientFactory,
) (filesNFSVersionGetter, error) {
	credentials, err := filesCredentialsFromProvisionerSecret(ctx, remoteClient, sc)
	if err == nil {
		directClient, err := newClient(credentials)
		if err != nil {
			return nil, fmt.Errorf("failed to create Nutanix Files client: %w", err)
		}
		return cachedFilesNFSVersionGetter{
			cache: cache,
			key: strings.Join(
				[]string{"direct", credentials.Endpoint, credentials.Username, fsRef.identifier},
				"\x00",
			),
			get: func(ctx context.Context) (nfsVersion, error) {
				// The Files SDK does not accept a context, so an unresponsive file server
				// would otherwise hold the check for the SDK's own timeout.
				version, err := callWithContext(ctx, func() (convergedv4.FilesNFSVersion, error) {
					return directClient.FilesNFSVersion(ctx)
				})
				return mapNFSVersion(version), err
			},
		}, nil
	}
	if pcClient == nil {
		return nil, fmt.Errorf("no usable credentials to query Nutanix Files: %w", err)
	}
	return cachedFilesNFSVersionGetter{
		cache: cache,
		key:   "prism-central" + "\x00" + fsRef.identifier,
		get: func(ctx context.Context) (nfsVersion, error) {
			version, err := pcClient.FilesNFSVersionFromPC(ctx, fsRef.identifier)
			return mapNFSVersion(version), err
		},
	}, nil
}

func filesCredentialsFromProvisionerSecret(
	ctx context.Context,
	remoteClient ctrlclient.Client,
	sc *storagev1.StorageClass,
) (*prismgoclient.Credentials, error) {
	name := sc.Parameters[csiParameterKeyProvisionerSecretName]
	namespace := sc.Parameters[csiParameterKeyProvisionerSecretNamespace]
	if name == "" || namespace == "" {
		return nil, fmt.Errorf("StorageClass %q does not reference a CSI provisioner secret", sc.Name)
	}
	getCtx, cancel := context.WithTimeout(ctx, filesNFSv4SubCallTimeout)
	defer cancel()
	secret := &corev1.Secret{}
	if err := remoteClient.Get(getCtx, types.NamespacedName{Name: name, Namespace: namespace}, secret); err != nil {
		return nil, fmt.Errorf("failed to get CSI provisioner secret %s/%s: %w", namespace, name, err)
	}
	raw, ok := secret.Data[filesKeySecretDataKey]
	if !ok {
		return nil, fmt.Errorf(
			"CSI provisioner secret %s/%s does not contain usable Nutanix Files credentials",
			namespace,
			name,
		)
	}
	parts := strings.SplitN(strings.TrimSpace(string(raw)), ":", 3)
	if len(parts) != 3 || parts[0] == "" {
		return nil, fmt.Errorf("files-key in secret %s/%s is malformed", namespace, name)
	}
	host, port := splitHostPort(parts[0], defaultNutanixFilesAPIPort)
	return &prismgoclient.Credentials{
		Endpoint: fmt.Sprintf("%s:%d", host, port),
		URL:      fmt.Sprintf("https://%s:%d", host, port),
		Username: parts[1],
		Password: parts[2],
		Insecure: true,
	}, nil
}

func splitHostPort(endpoint string, defaultPort int) (host string, port int) {
	endpoint = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(endpoint), "https://"), "http://")
	host, portStr, found := strings.Cut(endpoint, ":")
	if !found {
		return endpoint, defaultPort
	}
	value, err := strconv.Atoi(strings.TrimSpace(portStr))
	if err != nil || value <= 0 {
		return host, defaultPort
	}
	return host, value
}

func mapNFSVersion(version convergedv4.FilesNFSVersion) nfsVersion {
	switch version {
	case convergedv4.FilesNFSVersionV3:
		return nfsVersionV3
	case convergedv4.FilesNFSVersionV4:
		return nfsVersionV4
	case convergedv4.FilesNFSVersionV3V4:
		return nfsVersionV3V4
	default:
		return nfsVersionUnknown
	}
}
