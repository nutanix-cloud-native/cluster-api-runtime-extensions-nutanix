// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

type namedStub struct{}

func (namedStub) Name() string { return "stub" }

type fullHooksStub struct {
	bccFn func(
		context.Context,
		*runtimehooksv1.BeforeClusterCreateRequest,
		*runtimehooksv1.BeforeClusterCreateResponse,
	)
	acpiFn func(
		context.Context,
		*runtimehooksv1.AfterControlPlaneInitializedRequest,
		*runtimehooksv1.AfterControlPlaneInitializedResponse,
	)
	bcuFn func(
		context.Context,
		*runtimehooksv1.BeforeClusterUpgradeRequest,
		*runtimehooksv1.BeforeClusterUpgradeResponse,
	)
	acpuFn func(
		context.Context,
		*runtimehooksv1.AfterControlPlaneUpgradeRequest,
		*runtimehooksv1.AfterControlPlaneUpgradeResponse,
	)
	bcdFn func(
		context.Context,
		*runtimehooksv1.BeforeClusterDeleteRequest,
		*runtimehooksv1.BeforeClusterDeleteResponse,
	)
	dvFn func(
		context.Context,
		*runtimehooksv1.DiscoverVariablesRequest,
		*runtimehooksv1.DiscoverVariablesResponse,
	)
}

func (fullHooksStub) Name() string { return "caren" }

func (s fullHooksStub) BeforeClusterCreate(
	ctx context.Context,
	req *runtimehooksv1.BeforeClusterCreateRequest,
	resp *runtimehooksv1.BeforeClusterCreateResponse,
) {
	if s.bccFn != nil {
		s.bccFn(ctx, req, resp)
		return
	}
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func (s fullHooksStub) AfterControlPlaneInitialized(
	ctx context.Context,
	req *runtimehooksv1.AfterControlPlaneInitializedRequest,
	resp *runtimehooksv1.AfterControlPlaneInitializedResponse,
) {
	if s.acpiFn != nil {
		s.acpiFn(ctx, req, resp)
		return
	}
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func (s fullHooksStub) BeforeClusterUpgrade(
	ctx context.Context,
	req *runtimehooksv1.BeforeClusterUpgradeRequest,
	resp *runtimehooksv1.BeforeClusterUpgradeResponse,
) {
	if s.bcuFn != nil {
		s.bcuFn(ctx, req, resp)
		return
	}
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func (s fullHooksStub) AfterControlPlaneUpgrade(
	ctx context.Context,
	req *runtimehooksv1.AfterControlPlaneUpgradeRequest,
	resp *runtimehooksv1.AfterControlPlaneUpgradeResponse,
) {
	if s.acpuFn != nil {
		s.acpuFn(ctx, req, resp)
		return
	}
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func (s fullHooksStub) BeforeClusterDelete(
	ctx context.Context,
	req *runtimehooksv1.BeforeClusterDeleteRequest,
	resp *runtimehooksv1.BeforeClusterDeleteResponse,
) {
	if s.bcdFn != nil {
		s.bcdFn(ctx, req, resp)
		return
	}
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func (s fullHooksStub) DiscoverVariables(
	ctx context.Context,
	req *runtimehooksv1.DiscoverVariablesRequest,
	resp *runtimehooksv1.DiscoverVariablesResponse,
) {
	if s.dvFn != nil {
		s.dvFn(ctx, req, resp)
		return
	}
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func (fullHooksStub) GeneratePatches(
	_ context.Context,
	_ *runtimehooksv1.GeneratePatchesRequest,
	resp *runtimehooksv1.GeneratePatchesResponse,
) {
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func (fullHooksStub) ValidateTopology(
	_ context.Context,
	_ *runtimehooksv1.ValidateTopologyRequest,
	resp *runtimehooksv1.ValidateTopologyResponse,
) {
	resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
}

func TestLifecycleHookTimeoutHierarchy(t *testing.T) {
	t.Parallel()

	assert.Less(
		t,
		DefaultLifecycleHookHandlerTimeout,
		time.Duration(LifecycleHookTimeoutSeconds)*time.Second,
		"server-side handler timeout must finish strictly before Cluster API's advertised HTTP hook timeout",
	)
}

func TestWithTimeout_EdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("non-positive timeout leaves context unwrapped", func(t *testing.T) {
		t.Parallel()

		var hasDeadline bool
		wrapped := withTimeout(
			0,
			func(
				ctx context.Context,
				_ *runtimehooksv1.BeforeClusterCreateRequest,
				resp *runtimehooksv1.BeforeClusterCreateResponse,
			) {
				_, hasDeadline = ctx.Deadline()
				resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
			},
		)

		resp := &runtimehooksv1.BeforeClusterCreateResponse{}
		wrapped(context.Background(), &runtimehooksv1.BeforeClusterCreateRequest{}, resp)
		assert.False(t, hasDeadline)
		assert.Equal(t, runtimehooksv1.ResponseStatusSuccess, resp.Status)
	})

	t.Run("parent context cancellation forces Failure with canceled message", func(t *testing.T) {
		t.Parallel()

		parentCtx, cancel := context.WithCancel(context.Background())
		cancel()

		wrapped := withTimeout(
			time.Minute,
			func(
				_ context.Context,
				_ *runtimehooksv1.BeforeClusterDeleteRequest,
				resp *runtimehooksv1.BeforeClusterDeleteResponse,
			) {
				resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
				resp.SetRetryAfterSeconds(10)
			},
		)

		resp := &runtimehooksv1.BeforeClusterDeleteResponse{}
		wrapped(parentCtx, &runtimehooksv1.BeforeClusterDeleteRequest{}, resp)
		assert.Equal(t, runtimehooksv1.ResponseStatusFailure, resp.Status)
		assert.Equal(t, int32(0), resp.RetryAfterSeconds)
		assert.Contains(t, resp.Message, "lifecycle hook canceled: context canceled")
	})
}

func TestNewWebhookServer_ImplementsWebhookServer(t *testing.T) {
	t.Parallel()
	opts := NewServerOptions()
	opts.webhookPort = 0
	opts.webhookCertDir = t.TempDir()
	ws, err := NewWebhookServer(opts)
	require.NoError(t, err)
	require.NotNil(t, ws)
	_, ok := any(ws).(webhook.Server)
	assert.True(t, ok)
}

func TestAddHandlersAndAdmissionShareListener(t *testing.T) {
	t.Parallel()

	certDir := t.TempDir()
	require.NoError(t, writeTestServingCerts(certDir))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	opts := NewServerOptions()
	opts.webhookPort = port
	opts.webhookCertDir = certDir

	ws, err := NewWebhookServer(opts)
	require.NoError(t, err)
	require.NoError(t, AddHandlers(ws, namedStub{}))

	ws.Register("/mutate-test", &webhook.Admission{
		Handler: admission.HandlerFunc(func(_ context.Context, _ admission.Request) admission.Response {
			return admission.Allowed("")
		}),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- ws.Start(ctx) }()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test-only
		},
	}
	require.Eventually(t, func() bool {
		resp, err := client.Post(
			fmt.Sprintf("https://127.0.0.1:%d/hooks.runtime.cluster.x-k8s.io/v1alpha1/discovery", port),
			"application/json",
			nil,
		)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode == http.StatusOK
	}, 10*time.Second, 50*time.Millisecond)

	resp, err := client.Post(
		fmt.Sprintf("https://127.0.0.1:%d/mutate-test", port),
		"application/json",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	// Admission may 400 on empty body; connection + TLS + route hit is enough.
	assert.NotEqual(t, http.StatusNotFound, resp.StatusCode)

	cancel()
	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func TestServerOptions_NoAdmissionCertDirFlag(t *testing.T) {
	t.Parallel()
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	NewServerOptions().AddFlags(fs)
	assert.Nil(t, fs.Lookup("admission-webhook-cert-dir"))
	assert.NotNil(t, fs.Lookup("webhook-port"))
	assert.NotNil(t, fs.Lookup("webhook-cert-dir"))
}

func TestAddHandlers_DefaultLifecycleHookHandlerTimeoutDeadline(t *testing.T) {
	t.Parallel()

	certDir := t.TempDir()
	require.NoError(t, writeTestServingCerts(certDir))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	opts := NewServerOptions()
	opts.webhookPort = port
	opts.webhookCertDir = certDir

	ws, err := NewWebhookServer(opts)
	require.NoError(t, err)

	var (
		lifecycleHasDeadline bool
		lifecycleRemaining   time.Duration
		mutationHasDeadline  bool
	)

	stub := fullHooksStub{
		acpiFn: func(
			ctx context.Context,
			_ *runtimehooksv1.AfterControlPlaneInitializedRequest,
			resp *runtimehooksv1.AfterControlPlaneInitializedResponse,
		) {
			deadline, ok := ctx.Deadline()
			lifecycleHasDeadline = ok
			if ok {
				lifecycleRemaining = time.Until(deadline)
			}
			resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		},
		dvFn: func(
			ctx context.Context,
			_ *runtimehooksv1.DiscoverVariablesRequest,
			resp *runtimehooksv1.DiscoverVariablesResponse,
		) {
			_, mutationHasDeadline = ctx.Deadline()
			resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		},
	}
	require.NoError(t, AddHandlers(ws, stub))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- ws.Start(ctx) }()

	httpClient := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test-only
		},
	}
	waitForDiscovery(t, httpClient, port)

	var acpiResp runtimehooksv1.AfterControlPlaneInitializedResponse
	postRuntimeHook(
		t,
		httpClient,
		port,
		"aftercontrolplaneinitialized/caren-acpi",
		runtimehooksv1.AfterControlPlaneInitializedRequest{
			TypeMeta: metav1.TypeMeta{
				APIVersion: runtimehooksv1.GroupVersion.String(),
				Kind:       "AfterControlPlaneInitializedRequest",
			},
			Cluster: testHookCluster(),
		},
		&acpiResp,
	)
	assert.Equal(t, runtimehooksv1.ResponseStatusSuccess, acpiResp.Status)
	assert.True(t, lifecycleHasDeadline, "AddHandlers must attach a context deadline to lifecycle hooks")
	assert.Greater(t, lifecycleRemaining, 20*time.Second)
	assert.LessOrEqual(t, lifecycleRemaining, DefaultLifecycleHookHandlerTimeout)

	var dvResp runtimehooksv1.DiscoverVariablesResponse
	postRuntimeHook(
		t,
		httpClient,
		port,
		"discovervariables/caren-dv",
		runtimehooksv1.DiscoverVariablesRequest{
			TypeMeta: metav1.TypeMeta{
				APIVersion: runtimehooksv1.GroupVersion.String(),
				Kind:       "DiscoverVariablesRequest",
			},
		},
		&dvResp,
	)
	assert.Equal(t, runtimehooksv1.ResponseStatusSuccess, dvResp.Status)
	assert.False(t, mutationHasDeadline, "AddHandlers must not attach a lifecycle timeout deadline to mutation hooks")

	cancel()
	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func TestAddHandlers_LifecycleTimeoutSecondsAndBoundedContext(t *testing.T) {
	t.Parallel()

	certDir := t.TempDir()
	require.NoError(t, writeTestServingCerts(certDir))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	opts := NewServerOptions()
	opts.webhookPort = port
	opts.webhookCertDir = certDir

	ws, err := NewWebhookServer(opts)
	require.NoError(t, err)

	stub := fullHooksStub{
		// bcc: returns on ctx.Done() without setting Failure (CAPI server pre-populates Success).
		bccFn: func(
			ctx context.Context,
			_ *runtimehooksv1.BeforeClusterCreateRequest,
			_ *runtimehooksv1.BeforeClusterCreateResponse,
		) {
			<-ctx.Done()
		},
		// acpi: sets explicit Failure and custom message on ctx.Done().
		acpiFn: func(
			ctx context.Context,
			_ *runtimehooksv1.AfterControlPlaneInitializedRequest,
			resp *runtimehooksv1.AfterControlPlaneInitializedResponse,
		) {
			<-ctx.Done()
			resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
			resp.SetMessage(fmt.Sprintf("addon timed out cleanly: %v", ctx.Err()))
		},
		// bcu: swallows ctx.Err() and sets Success (simulates KonnectorAgent-style fallback).
		bcuFn: func(
			ctx context.Context,
			_ *runtimehooksv1.BeforeClusterUpgradeRequest,
			resp *runtimehooksv1.BeforeClusterUpgradeResponse,
		) {
			<-ctx.Done()
			resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
		},
		// acpu: sets Success with a non-empty message before returning on timeout.
		acpuFn: func(
			ctx context.Context,
			_ *runtimehooksv1.AfterControlPlaneUpgradeRequest,
			resp *runtimehooksv1.AfterControlPlaneUpgradeResponse,
		) {
			<-ctx.Done()
			resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
			resp.SetMessage("partial upgrade progress")
		},
		// bcd: sets Success + RetryAfterSeconds > 0 + message on timeout (simulates parallel hook aggregation).
		bcdFn: func(
			ctx context.Context,
			_ *runtimehooksv1.BeforeClusterDeleteRequest,
			resp *runtimehooksv1.BeforeClusterDeleteResponse,
		) {
			<-ctx.Done()
			resp.SetStatus(runtimehooksv1.ResponseStatusSuccess)
			resp.SetRetryAfterSeconds(5)
			resp.SetMessage("waiting for LoadBalancer Services")
		},
	}
	require.NoError(t, addHandlersWithLifecycleTimeout(ws, 100*time.Millisecond, stub))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- ws.Start(ctx) }()

	httpClient := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test-only
		},
	}

	discoveryResp := waitForDiscovery(t, httpClient, port)

	handlersByName := make(map[string]runtimehooksv1.ExtensionHandler, len(discoveryResp.Handlers))
	for _, h := range discoveryResp.Handlers {
		handlersByName[h.Name] = h
	}

	for _, lifecycleName := range []string{"caren-bcc", "caren-acpi", "caren-bcu", "caren-acpu", "caren-bcd"} {
		h, ok := handlersByName[lifecycleName]
		require.True(t, ok, "missing handler %s", lifecycleName)
		require.NotNil(t, h.TimeoutSeconds, "expected TimeoutSeconds to be set for %s", lifecycleName)
		assert.Equal(t, int32(30), *h.TimeoutSeconds, "unexpected TimeoutSeconds for %s", lifecycleName)
	}

	for _, mutationName := range []string{"caren-dv", "caren-gp", "caren-vt"} {
		h, ok := handlersByName[mutationName]
		require.True(t, ok, "missing handler %s", mutationName)
		assert.Nil(t, h.TimeoutSeconds, "expected nil TimeoutSeconds for mutation handler %s", mutationName)
	}

	cluster := testHookCluster()

	var bccResp runtimehooksv1.BeforeClusterCreateResponse
	postRuntimeHook(
		t,
		httpClient,
		port,
		"beforeclustercreate/caren-bcc",
		runtimehooksv1.BeforeClusterCreateRequest{
			TypeMeta: metav1.TypeMeta{
				APIVersion: runtimehooksv1.GroupVersion.String(),
				Kind:       "BeforeClusterCreateRequest",
			},
			Cluster: cluster,
		},
		&bccResp,
	)
	assert.Equal(t, runtimehooksv1.ResponseStatusFailure, bccResp.Status)
	assert.Contains(t, bccResp.Message, "lifecycle hook timed out after 100ms")

	var acpiResp runtimehooksv1.AfterControlPlaneInitializedResponse
	postRuntimeHook(
		t,
		httpClient,
		port,
		"aftercontrolplaneinitialized/caren-acpi",
		runtimehooksv1.AfterControlPlaneInitializedRequest{
			TypeMeta: metav1.TypeMeta{
				APIVersion: runtimehooksv1.GroupVersion.String(),
				Kind:       "AfterControlPlaneInitializedRequest",
			},
			Cluster: cluster,
		},
		&acpiResp,
	)
	assert.Equal(t, runtimehooksv1.ResponseStatusFailure, acpiResp.Status)
	assert.Contains(t, acpiResp.Message, "addon timed out cleanly")
	assert.NotContains(t, acpiResp.Message, "lifecycle hook timed out after")

	var bcuResp runtimehooksv1.BeforeClusterUpgradeResponse
	postRuntimeHook(
		t,
		httpClient,
		port,
		"beforeclusterupgrade/caren-bcu",
		runtimehooksv1.BeforeClusterUpgradeRequest{
			TypeMeta: metav1.TypeMeta{
				APIVersion: runtimehooksv1.GroupVersion.String(),
				Kind:       "BeforeClusterUpgradeRequest",
			},
			Cluster:               cluster,
			FromKubernetesVersion: "v1.32.0",
			ToKubernetesVersion:   "v1.33.0",
		},
		&bcuResp,
	)
	assert.Equal(t, runtimehooksv1.ResponseStatusFailure, bcuResp.Status)
	assert.Equal(t, int32(0), bcuResp.RetryAfterSeconds)
	assert.Contains(t, bcuResp.Message, "lifecycle hook timed out after 100ms")

	var acpuResp runtimehooksv1.AfterControlPlaneUpgradeResponse
	postRuntimeHook(
		t,
		httpClient,
		port,
		"aftercontrolplaneupgrade/caren-acpu",
		runtimehooksv1.AfterControlPlaneUpgradeRequest{
			TypeMeta: metav1.TypeMeta{
				APIVersion: runtimehooksv1.GroupVersion.String(),
				Kind:       "AfterControlPlaneUpgradeRequest",
			},
			Cluster:           cluster,
			KubernetesVersion: "v1.33.0",
		},
		&acpuResp,
	)
	assert.Equal(t, runtimehooksv1.ResponseStatusFailure, acpuResp.Status)
	assert.Contains(t, acpuResp.Message, "lifecycle hook timed out after 100ms")
	assert.Contains(t, acpuResp.Message, "partial upgrade progress")

	var bcdResp runtimehooksv1.BeforeClusterDeleteResponse
	postRuntimeHook(
		t,
		httpClient,
		port,
		"beforeclusterdelete/caren-bcd",
		runtimehooksv1.BeforeClusterDeleteRequest{
			TypeMeta: metav1.TypeMeta{
				APIVersion: runtimehooksv1.GroupVersion.String(),
				Kind:       "BeforeClusterDeleteRequest",
			},
			Cluster: cluster,
		},
		&bcdResp,
	)
	assert.Equal(t, runtimehooksv1.ResponseStatusFailure, bcdResp.Status)
	assert.Equal(t, int32(0), bcdResp.RetryAfterSeconds)
	assert.Contains(t, bcdResp.Message, "lifecycle hook timed out after 100ms")
	assert.Contains(t, bcdResp.Message, "waiting for LoadBalancer Services")

	cancel()
	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func testHookCluster() clusterv1.Cluster {
	return clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-cluster",
			Namespace: "default",
		},
	}
}

func waitForDiscovery(t *testing.T, httpClient *http.Client, port int) runtimehooksv1.DiscoveryResponse {
	t.Helper()

	var discoveryResp runtimehooksv1.DiscoveryResponse
	require.Eventually(t, func() bool {
		resp, postErr := httpClient.Post(
			fmt.Sprintf("https://127.0.0.1:%d/hooks.runtime.cluster.x-k8s.io/v1alpha1/discovery", port),
			"application/json",
			bytes.NewReader(
				[]byte(`{"apiVersion":"hooks.runtime.cluster.x-k8s.io/v1alpha1","kind":"DiscoveryRequest"}`),
			),
		)
		if postErr != nil {
			return false
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false
		}
		return json.NewDecoder(resp.Body).Decode(&discoveryResp) == nil
	}, 10*time.Second, 50*time.Millisecond)

	return discoveryResp
}

func postRuntimeHook(t *testing.T, httpClient *http.Client, port int, hookPath string, reqBody, respBody any) {
	t.Helper()

	reqBytes, err := json.Marshal(reqBody)
	require.NoError(t, err)

	resp, err := httpClient.Post(
		fmt.Sprintf("https://127.0.0.1:%d/hooks.runtime.cluster.x-k8s.io/v1alpha1/%s", port, hookPath),
		"application/json",
		bytes.NewReader(reqBytes),
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.NewDecoder(resp.Body).Decode(respBody))
}

func writeTestServingCerts(dir string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	certOut, err := os.Create(filepath.Join(dir, "tls.crt"))
	if err != nil {
		return err
	}
	defer certOut.Close()
	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		return err
	}
	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	keyOut, err := os.Create(filepath.Join(dir, "tls.key"))
	if err != nil {
		return err
	}
	defer keyOut.Close()
	return pem.Encode(keyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})
}
