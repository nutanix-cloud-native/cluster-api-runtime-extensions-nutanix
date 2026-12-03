<!--
 Copyright 2026 Nutanix. All rights reserved.
 SPDX-License-Identifier: Apache-2.0
-->

# Feature Specification: Align lifecycle hook timeouts and enforce server-side timeout failure

**Jira Ticket**: [NCN-120229](https://jira.nutanix.com/browse/NCN-120229)
**Feature Branch**: `jimmi/lifecycle-hook-timeouts-5091`
**Created**: 2026-12-03
**Status**: Approved
**Input**: Align CAREN lifecycle hook timeouts with Cluster API's 30s maximum hook deadline, bound server-side lifecycle handler execution to 25s while enforcing `ResponseStatusFailure` on server deadline expiry, and keep addon waiter poll timeouts strictly below the server handler deadline.

## User Scenarios & Testing

### User Story 1 - Lifecycle hooks advertise 30s timeout and return structured failure before client cutoff (Priority: P1)

An operator provisions, upgrades, or deletes a Cluster managed by CAREN. When a lifecycle hook (`BeforeClusterCreate`, `AfterControlPlaneInitialized`, `BeforeClusterUpgrade`, `AfterControlPlaneUpgrade`, `BeforeClusterDelete`) takes longer than Cluster API's default `10s` hook timeout—or exceeds CAREN's `25s` server-side handler budget—CAREN returns a `200 OK` runtime hook response with `status: Failure` and a diagnostic error message before Cluster API's `30s` HTTP client deadline cancels the request stream.

**Why this priority**: Previously, `ExtensionHandler.TimeoutSeconds` was `nil` (`10s` default in Cluster API) while internal addon waiters polled for `30s`, causing Cluster API to abort with opaque `http request timeout expired` errors instead of surfacing the underlying addon readiness error.

**Independent Test**: Start the runtime webhook server, query `Discovery`, verify all five lifecycle handlers advertise `timeoutSeconds: 30` and all three mutation handlers keep `timeoutSeconds: nil`, and invoke each lifecycle hook with a blocking handler to confirm a structured `ResponseStatusFailure` JSON payload is returned before the HTTP client timeout fires.

**Acceptance Scenarios**:

1. **Given** CAREN registers runtime extension handlers via `server.AddHandlers`, **When** Cluster API calls `Discovery`, **Then** `BeforeClusterCreate`, `AfterControlPlaneInitialized`, `BeforeClusterUpgrade`, `AfterControlPlaneUpgrade`, and `BeforeClusterDelete` each advertise `timeoutSeconds: 30`, and `DiscoverVariables`, `GeneratePatches`, and `ValidateTopology` omit `timeoutSeconds` (`nil`).
2. **Given** a lifecycle hook handler Registered via `server.AddHandlers`, **When** the handler runs, **Then** its `context.Context` carries a server-side deadline bounded by `DefaultLifecycleHookHandlerTimeout` (`25s`), whereas topology mutation handlers do not have `DefaultLifecycleHookHandlerTimeout` applied.
3. **Given** any of the five lifecycle hooks blocks until the server-side handler deadline expires, **When** CAREN serializes the HTTP response, **Then** CAREN returns HTTP `200 OK` with `status: Failure` before Cluster API's `30s` client timeout expires.

---

### User Story 2 - Server-side deadline expiry never returns `ResponseStatusSuccess` (Priority: P1)

An operator deletes or updates a Cluster while a external dependency (for example Prism Central during `KonnectorAgent.BeforeClusterDelete`) or parallel sub-handler stalls past `DefaultLifecycleHookHandlerTimeout` (`25s`). Even if a handler catches `context.DeadlineExceeded` and sets `ResponseStatusSuccess`, or returns early leaving `runHooksInParallel`'s pre-populated `ResponseStatusSuccess` (with or without `RetryAfterSeconds`), `withTimeout` forces `ResponseStatusFailure` and clears `RetryAfterSeconds`.

**Why this priority**: Cluster API treats `ResponseStatusSuccess` with `RetryAfterSeconds == 0` on `BeforeClusterDelete` as `ok-to-delete`. Allowing a `25s` server-side timeout to escape as `Success` would let Cluster API delete the Cluster without finishing pre-delete cleanup (such as Prism Central unregistration).

**Independent Test**: Invoke lifecycle hooks (including `BeforeClusterDelete`) whose handler waits for `<-ctx.Done()` and either sets `ResponseStatusSuccess` + `RetryAfterSeconds: 5` + message or leaves status unset; verify the HTTP response has `status: Failure`, `retryAfterSeconds: 0`, and a timeout message that preserves any diagnostic context already written to `resp.Message`.

**Acceptance Scenarios**:

1. **Given** a `BeforeClusterDelete` handler blocks until `timeoutCtx` expires and sets `Status: Success` and `RetryAfterSeconds: 5`, **When** `withTimeout` returns, **Then** `resp.GetStatus()` is `Failure`, `resp.RetryAfterSeconds` is `0`, and `resp.GetMessage()` reports the lifecycle hook timeout while preserving any existing handler message.
2. **Given** a lifecycle handler blocks until `timeoutCtx` expires and already sets `Status: Failure` with its own diagnostic message, **When** `withTimeout` returns, **Then** the handler's `Failure` status and message are preserved unchanged.

---

### User Story 3 - Addon readiness waiters fit within the server-side handler budget (Priority: P2)

When `addons.WithDefaultWaiter()` or Cilium's readiness waiters (`waitForCiliumConfigMapToBeUpdatedWithKubeProxyReplacement`, `forceCiliumRollout`, `waitForCiliumPreflightDaemonset`, `waitForCiliumPreflightDeployment`) time out waiting on a single Kubernetes resource, the waiter's `20s` poll timeout expires strictly before the `25s` server-side handler deadline so the specific resource readiness error is returned cleanly. Multi-step handlers (`CiliumCNI` preflight + rollout, `CNCFDistribution`) remain bounded overall by `withTimeout` (`25s`).

**Why this priority**: Ensures single-waiter polls surface resource-specific timeout errors rather than generic server context deadline errors, while multi-waiter flows still terminate cleanly before Cluster API's `30s` cutoff.

**Independent Test**: Unit tests assert `defaultWaitTimeout < server.DefaultLifecycleHookHandlerTimeout` and `server.DefaultLifecycleHookHandlerTimeout < time.Duration(server.LifecycleHookTimeoutSeconds)*time.Second`.

**Acceptance Scenarios**:

1. **Given** `addons` and `cilium` packages, **When** inspecting waiter constants, **Then** `defaultWaitTimeout` is `20s` (strictly less than `25s` `DefaultLifecycleHookHandlerTimeout`), and `addons.defaultWaitInterval` is a `2s` constant.
2. **Given** existing managed Clusters, **When** CAREN is upgraded, **Then** no topology mutation `GeneratePatches` output changes and no Machine rollouts occur.

### Edge Cases

- Handler catches `ctx.Err()` (`context.DeadlineExceeded`) and mistakenly writes `ResponseStatusSuccess` (e.g., `KonnectorAgent.BeforeClusterDelete`): `withTimeout` overrides status to `ResponseStatusFailure`.
- Sibling handler in `runHooksInParallel` returns `ResponseStatusSuccess` with `RetryAfterSeconds: 5` while another handler returns early on `ctx.Done()` without setting `Failure`: `withTimeout` forces `ResponseStatusFailure` and resets `RetryAfterSeconds` to `0`.
- Multi-waiter handler (`CiliumCNI.BeforeClusterUpgrade` running preflight + Helm apply + rollout, or `CNCFDistribution` running Helm apply + Service LoadBalancer wait) exceeds `25s` across sequential `20s` waiters: `withTimeout` cancels the shared context at `25s` and returns `ResponseStatusFailure` well before Cluster API's `30s` HTTP timeout.
- Non-positive `timeout <= 0` passed to `withTimeout`: returns the unwrapped handler function unchanged.

## Requirements

### Functional Requirements

- **FR-001**: `common/pkg/server` MUST set `TimeoutSeconds` to `30` (`LifecycleHookTimeoutSeconds`) on all five lifecycle `ExtensionHandler` registrations (`BeforeClusterCreate`, `AfterControlPlaneInitialized`, `BeforeClusterUpgrade`, `AfterControlPlaneUpgrade`, `BeforeClusterDelete`).
- **FR-002**: `common/pkg/server` MUST keep `TimeoutSeconds` unset (`nil`) on all topology mutation `ExtensionHandler` registrations (`DiscoverVariables`, `GeneratePatches`, `ValidateTopology`) and MUST NOT wrap mutation handlers with `DefaultLifecycleHookHandlerTimeout`.
- **FR-003**: `server.AddHandlers` MUST wrap all five lifecycle hook `HandlerFunc`s with `withTimeout(DefaultLifecycleHookHandlerTimeout, ...)` where `DefaultLifecycleHookHandlerTimeout` is `25s` (`< 30s`).
- **FR-004**: When the `withTimeout` child context expires (`timeoutCtx.Err() != nil`) and `resp.GetStatus() != runtimehooksv1.ResponseStatusFailure`, `withTimeout` MUST set `resp.SetStatus(runtimehooksv1.ResponseStatusFailure)`, reset `RetryAfterSeconds` to `0` if `resp` implements `runtimehooksv1.RetryResponseObject`, and populate a descriptive timeout message (preserving any non-empty existing `resp.GetMessage()`).
- **FR-005**: `pkg/handlers/lifecycle/addons` MUST define `defaultWaitInterval = 2 * time.Second` and `defaultWaitTimeout = 20 * time.Second` as `const` values strictly below `server.DefaultLifecycleHookHandlerTimeout`.
- **FR-006**: `pkg/handlers/lifecycle/cni/cilium` MUST define `defaultWaitTimeout = 20 * time.Second` strictly below `server.DefaultLifecycleHookHandlerTimeout`, with unit tests in `handler_test.go` rather than `template_test.go`.
- **FR-007**: This change MUST NOT alter any topology mutation handler `GeneratePatches` output or require a handler version bump.

## Success Criteria

### Measurable Outcomes

- **SC-001**: All 5 lifecycle hooks advertise `timeoutSeconds: 30` in `DiscoveryResponse`, and all 5 enforce server-side timeout failure (`status: Failure`, `retryAfterSeconds: 0`) over HTTPS when handlers block past the server deadline.
- **SC-002**: `AddHandlers` wires `DefaultLifecycleHookHandlerTimeout` (`25s`) onto lifecycle handler contexts and leaves mutation handler contexts without that deadline.
- **SC-003**: Unit tests enforce the strict inequality chain `defaultWaitTimeout (20s) < DefaultLifecycleHookHandlerTimeout (25s) < LifecycleHookTimeoutSeconds (30s)`.
- **SC-004**: Zero files under `pkg/handlers/*/mutation/` are modified.
