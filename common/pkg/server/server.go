// Copyright 2023 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/pflag"
	runtimecatalog "sigs.k8s.io/cluster-api/api/runtime/catalog"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	runtimeserver "sigs.k8s.io/cluster-api/exp/runtime/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/lifecycle"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
)

const (
	// LifecycleHookTimeoutSeconds is advertised to Cluster API via Discovery for lifecycle hooks.
	// Cluster API permits at most 30s and defaults nil to 10s.
	LifecycleHookTimeoutSeconds int32 = 30

	// DefaultLifecycleHookHandlerTimeout bounds lifecycle handler execution on the server side
	// so CAREN can return a structured ResponseStatusFailure before Cluster API's 30s HTTP
	// client deadline cancels the request stream.
	DefaultLifecycleHookHandlerTimeout = 25 * time.Second
)

type ServerOptions struct {
	webhookPort    int
	webhookCertDir string
}

func NewServerOptions() *ServerOptions {
	return &ServerOptions{
		webhookPort: 9443,
	}
}

func (s *ServerOptions) AddFlags(fs *pflag.FlagSet) {
	fs.IntVar(&s.webhookPort, "webhook-port", s.webhookPort, "Webhook Server port")

	fs.StringVar(
		&s.webhookCertDir,
		"webhook-cert-dir",
		s.webhookCertDir,
		"Webhook server cert dir.",
	)
}

// NewWebhookServer creates a CAPI runtime extension server that implements
// controller-runtime's webhook.Server. Use it as manager.Options.WebhookServer so
// admission and runtime hooks share one HTTPS listener. Call AddHandlers before
// manager.Start; do not Start the server separately.
func NewWebhookServer(opts *ServerOptions) (webhook.Server, error) {
	catalog := runtimecatalog.New()
	_ = runtimehooksv1.AddToCatalog(catalog)

	return runtimeserver.New(runtimeserver.Options{
		Catalog: catalog,
		Port:    opts.webhookPort,
		CertDir: opts.webhookCertDir,
	})
}

// AddHandlers registers runtime extension handlers on a server returned by
// NewWebhookServer. Path registration and listening happen in the server's Start,
// which the manager invokes.
func AddHandlers(s webhook.Server, hooks ...handlers.Named) error {
	return addHandlersWithLifecycleTimeout(s, DefaultLifecycleHookHandlerTimeout, hooks...)
}

func addHandlersWithLifecycleTimeout(
	s webhook.Server,
	handlerTimeout time.Duration,
	hooks ...handlers.Named,
) error {
	rs, ok := s.(*runtimeserver.Server)
	if !ok {
		return fmt.Errorf("webhook server is %T, want *runtimeserver.Server", s)
	}

	for _, h := range hooks {
		if t, ok := h.(lifecycle.BeforeClusterCreate); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:           runtimehooksv1.BeforeClusterCreate,
				Name:           strings.ToLower(h.Name()) + "-bcc",
				TimeoutSeconds: new(LifecycleHookTimeoutSeconds),
				HandlerFunc:    withTimeout(handlerTimeout, t.BeforeClusterCreate),
			}); err != nil {
				return err
			}
		}

		if t, ok := h.(lifecycle.AfterControlPlaneInitialized); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:           runtimehooksv1.AfterControlPlaneInitialized,
				Name:           strings.ToLower(h.Name()) + "-acpi",
				TimeoutSeconds: new(LifecycleHookTimeoutSeconds),
				HandlerFunc:    withTimeout(handlerTimeout, t.AfterControlPlaneInitialized),
			}); err != nil {
				return err
			}
		}

		if t, ok := h.(lifecycle.BeforeClusterUpgrade); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:           runtimehooksv1.BeforeClusterUpgrade,
				Name:           strings.ToLower(h.Name()) + "-bcu",
				TimeoutSeconds: new(LifecycleHookTimeoutSeconds),
				HandlerFunc:    withTimeout(handlerTimeout, t.BeforeClusterUpgrade),
			}); err != nil {
				return err
			}
		}

		if t, ok := h.(lifecycle.AfterControlPlaneUpgrade); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:           runtimehooksv1.AfterControlPlaneUpgrade,
				Name:           h.Name() + "-acpu",
				TimeoutSeconds: new(LifecycleHookTimeoutSeconds),
				HandlerFunc:    withTimeout(handlerTimeout, t.AfterControlPlaneUpgrade),
			}); err != nil {
				return err
			}
		}

		if t, ok := h.(lifecycle.BeforeClusterDelete); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:           runtimehooksv1.BeforeClusterDelete,
				Name:           strings.ToLower(h.Name()) + "-bcd",
				TimeoutSeconds: new(LifecycleHookTimeoutSeconds),
				HandlerFunc:    withTimeout(handlerTimeout, t.BeforeClusterDelete),
			}); err != nil {
				return err
			}
		}

		if t, ok := h.(mutation.DiscoverVariables); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:        runtimehooksv1.DiscoverVariables,
				Name:        strings.ToLower(h.Name()) + "-dv",
				HandlerFunc: t.DiscoverVariables,
			}); err != nil {
				return err
			}
		}

		if t, ok := h.(mutation.GeneratePatches); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:        runtimehooksv1.GeneratePatches,
				Name:        strings.ToLower(h.Name()) + "-gp",
				HandlerFunc: t.GeneratePatches,
			}); err != nil {
				return err
			}
		}

		if t, ok := h.(mutation.ValidateTopology); ok {
			if err := rs.AddExtensionHandler(runtimeserver.ExtensionHandler{
				Hook:        runtimehooksv1.ValidateTopology,
				Name:        strings.ToLower(h.Name()) + "-vt",
				HandlerFunc: t.ValidateTopology,
			}); err != nil {
				return err
			}
		}
	}

	return nil
}

func withTimeout[Req runtimehooksv1.RequestObject, Resp runtimehooksv1.ResponseObject](
	timeout time.Duration,
	fn func(context.Context, Req, Resp),
) func(context.Context, Req, Resp) {
	if timeout <= 0 {
		return fn
	}

	return func(ctx context.Context, req Req, resp Resp) {
		timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		fn(timeoutCtx, req, resp)
		if err := timeoutCtx.Err(); err != nil && resp.GetStatus() != runtimehooksv1.ResponseStatusFailure {
			resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
			if retryResp, ok := any(resp).(runtimehooksv1.RetryResponseObject); ok {
				retryResp.SetRetryAfterSeconds(0)
			}
			msg := fmt.Sprintf("lifecycle hook timed out after %s: %v", timeout, err)
			if !errors.Is(err, context.DeadlineExceeded) {
				msg = fmt.Sprintf("lifecycle hook canceled: %v", err)
			}
			if existing := resp.GetMessage(); existing != "" {
				msg = fmt.Sprintf("%s (%s)", msg, existing)
			}
			resp.SetMessage(msg)
		}
	}
}
