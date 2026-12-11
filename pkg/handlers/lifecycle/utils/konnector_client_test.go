// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	prismgoclient "github.com/nutanix-cloud-native/prism-go-client"
)

func newDistinctCATLSServer(t *testing.T, handler http.Handler) (*httptest.Server, string) {
	t.Helper()

	privKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &privKey.PublicKey, privKey)
	require.NoError(t, err)

	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM, err := x509.MarshalECPrivateKey(privKey)
	require.NoError(t, err)
	keyPEMBytes := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyPEM})

	tlsCert, err := tls.X509KeyPair(pemBytes, keyPEMBytes)
	require.NoError(t, err)

	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{tlsCert},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	return srv, base64.StdEncoding.EncodeToString(pemBytes)
}

func TestNewPrismCentralKonnectorClient_ConcurrentIsolatedTransports(t *testing.T) {
	t.Parallel()

	const clusterUUID = "11111111-2222-3333-4444-555566667777"

	newRegServer := func(t *testing.T, name string) (*httptest.Server, string) {
		t.Helper()
		return newDistinctCATLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"name":%q,"uuid":%q,"status":"kActive"}`, name, clusterUUID)
		}))
	}

	srvCA1, bundle1 := newRegServer(t, "cluster-ca1")
	srvCA2, bundle2 := newRegServer(t, "cluster-ca2")
	srvInsecure, _ := newRegServer(t, "cluster-insecure")

	// Verify caller's Credentials struct is not mutated when a trust bundle is provided.
	callerCreds := prismgoclient.Credentials{
		Endpoint: srvCA1.Listener.Addr().String(),
		URL:      srvCA1.URL,
		Username: "admin",
		Password: "secret",
		Insecure: true,
	}
	_, err := NewPrismCentralKonnectorClient(&callerCreds, bundle1)
	require.NoError(t, err)
	assert.True(t, callerCreds.Insecure, "NewPrismCentralKonnectorClient must not mutate caller credentials")

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			c1, err := NewPrismCentralKonnectorClient(&prismgoclient.Credentials{
				Endpoint: srvCA1.Listener.Addr().String(),
				URL:      srvCA1.URL,
				Username: "admin",
				Password: "secret",
			}, bundle1)
			if !assert.NoError(t, err) {
				return
			}
			reg1, err := c1.GetClusterRegistration(context.Background(), clusterUUID)
			if assert.NoError(t, err) && assert.NotNil(t, reg1.Name) {
				assert.Equal(t, "cluster-ca1", *reg1.Name)
			}

			// Cross-CA request must fail TLS verification (proving InsecureSkipVerify and RootCAs do not leak).
			cWrongCA, err := NewPrismCentralKonnectorClient(&prismgoclient.Credentials{
				Endpoint: srvCA2.Listener.Addr().String(),
				URL:      srvCA2.URL,
				Username: "admin",
				Password: "secret",
			}, bundle1)
			if assert.NoError(t, err) {
				_, err = cWrongCA.GetClusterRegistration(context.Background(), clusterUUID)
				assert.Error(t, err, "client with CA1 bundle must reject server signed by CA2")
			}
		})

		wg.Go(func() {
			c2, err := NewPrismCentralKonnectorClient(&prismgoclient.Credentials{
				Endpoint: srvCA2.Listener.Addr().String(),
				URL:      srvCA2.URL,
				Username: "admin",
				Password: "secret",
			}, bundle2)
			if !assert.NoError(t, err) {
				return
			}
			reg2, err := c2.GetClusterRegistration(context.Background(), clusterUUID)
			if assert.NoError(t, err) && assert.NotNil(t, reg2.Name) {
				assert.Equal(t, "cluster-ca2", *reg2.Name)
			}
		})

		wg.Go(func() {
			cInsec, err := NewPrismCentralKonnectorClient(&prismgoclient.Credentials{
				Endpoint: srvInsecure.Listener.Addr().String(),
				URL:      srvInsecure.URL,
				Username: "admin",
				Password: "secret",
				Insecure: true,
			}, "")
			if !assert.NoError(t, err) {
				return
			}
			regInsec, err := cInsec.GetClusterRegistration(context.Background(), clusterUUID)
			if assert.NoError(t, err) && assert.NotNil(t, regInsec.Name) {
				assert.Equal(t, "cluster-insecure", *regInsec.Name)
			}
		})
	}
	wg.Wait()
}

func TestPrismCentralKonnectorClient_ListAndDeleteMethods(t *testing.T) {
	t.Parallel()

	var nilClient *PrismCentralKonnectorClient
	_, err := nilClient.ListClusterRegistrations(context.Background())
	require.Error(t, err)
	require.Error(t, nilClient.DeleteClusterRegistration(context.Background(), "uuid", true))
	require.Error(t, nilClient.DeleteClusterRegistrationKubeconfig(context.Background(), "uuid", true))

	const clusterUUID = "22222222-3333-4444-5555-666677778888"
	var regDeletedForce, kcDeletedForce atomic.Bool

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/karbon/v1-alpha.1/k8s/cluster-registrations/":
			_, _ = fmt.Fprintf(
				w,
				`[{"name":"my-cluster","uuid":%q,"k8s_distribution":"Nutanix Kubernetes Platform","status":"kActive"}]`,
				clusterUUID,
			)
		case r.Method == http.MethodDelete &&
			r.URL.Path == "/karbon/v1-alpha.1/k8s/cluster-registrations/"+clusterUUID+"/kubeconfig":
			kcDeletedForce.Store(r.URL.Query().Get("force") == "true")
			_, _ = w.Write([]byte(`{"task_uuid":"task-kc-1"}`))
		case r.Method == http.MethodDelete &&
			r.URL.Path == "/karbon/v1-alpha.1/k8s/cluster-registrations/"+clusterUUID:
			regDeletedForce.Store(r.URL.Query().Get("force") == "true")
			_, _ = fmt.Fprintf(
				w,
				`{"cluster_name":"my-cluster","cluster_uuid":%q,"task_uuid":"task-del-1"}`,
				clusterUUID,
			)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	pcClient, err := NewPrismCentralKonnectorClient(&prismgoclient.Credentials{
		Endpoint: srv.Listener.Addr().String(),
		URL:      srv.URL,
		Username: "admin",
		Password: "secret",
		Insecure: true,
	}, "")
	require.NoError(t, err)

	regs, err := pcClient.ListClusterRegistrations(context.Background())
	require.NoError(t, err)
	require.Len(t, regs, 1)
	require.NotNil(t, regs[0].Name)
	assert.Equal(t, "my-cluster", *regs[0].Name)
	assert.Equal(t, clusterUUID, regs[0].UUID)

	require.NoError(t, pcClient.DeleteClusterRegistrationKubeconfig(context.Background(), clusterUUID, true))
	require.NoError(t, pcClient.DeleteClusterRegistration(context.Background(), clusterUUID, true))
	assert.True(t, kcDeletedForce.Load(), "expected force=true on kubeconfig delete")
	assert.True(t, regDeletedForce.Load(), "expected force=true on registration delete")
}
