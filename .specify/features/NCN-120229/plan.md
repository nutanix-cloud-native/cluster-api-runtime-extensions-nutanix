<!--
 Copyright 2026 Nutanix. All rights reserved.
 SPDX-License-Identifier: Apache-2.0
-->

# Align Lifecycle Hook Timeouts Implementation Plan

**Goal:** Advertise `TimeoutSeconds: 30` on all CAREN lifecycle runtime hooks, bound server-side lifecycle handler execution to `25s` while guaranteeing `ResponseStatusFailure` (and `RetryAfterSeconds == 0`) when the server deadline expires, and keep addon readiness poll timeouts (`20s`) strictly below the `25s` server handler deadline.

**Architecture:** `common/pkg/server` owns runtime hook registration (`AddHandlers`) and wraps all five lifecycle hooks with `withTimeout(DefaultLifecycleHookHandlerTimeout, ...)`. If `timeoutCtx.Err() != nil` after the handler returns and `resp.GetStatus() != ResponseStatusFailure`, `withTimeout` overrides the response to `ResponseStatusFailure`, clears `RetryAfterSeconds` on `RetryResponseObject` responses, and records the timeout message (preserving any existing message context). Single-resource readiness waiters in `pkg/handlers/lifecycle/addons` and `pkg/handlers/lifecycle/cni/cilium` use a `20s` timeout so single-waiter failures report resource-specific diagnostics before the `25s` server deadline fires.

**Tech Stack:** Go, Cluster API `api/runtime/hooks/v1alpha1` & `exp/runtime/server`, `controller-runtime`, `testify`, Ginkgo/Gomega (`envtest`).

**Branch**: `jimmi/lifecycle-hook-timeouts-5091`
**Date**: 2026-12-03
**Spec**: [./spec.md](./spec.md)

## Global Constraints

- No topology mutation handler changes or version bumps (`FR-007`).
- Preserve existing handler diagnostic messages when `resp.GetStatus() == ResponseStatusFailure` already on context timeout.
- Follow `.golangci.yml` import aliases and license header rules (`2026` on new files).
- Run toolchains via `devbox run --`.

---

## Constitution Check

| Principle | Status | Notes |
| --- | --- | --- |
| I. API-First | Pass | No API/CRD schema changes. |
| II. Handler-per-Provider | Pass | Changes limited to shared `common/pkg/server` and generic lifecycle addon packages. |
| III. Library-First | Pass | Timeout enforcement lives in `common/pkg/server`; `cmd/` untouched. |
| IV. Tests Required | Pass | Unit tests in `common/pkg/server`, `pkg/handlers/lifecycle/addons`, and `pkg/handlers/lifecycle/cni/cilium`. |
| V. Code Style | Pass | Uses standard import aliases (`runtimehooksv1`, `clusterv1`, `metav1`); comments explain why. |
| VI. Dependency Management | Pass | No `go.mod` dependency changes. |
| VII. Handler Version Safety | Pass | Zero edits under `pkg/handlers/*/mutation/`. |
| VIII. Handler Documentation | Pass | Internal timeout alignment does not change user-facing ClusterClass configuration or YAML variables. |

---

## Project Structure

### Documentation (this feature)

```text
.specify/features/NCN-120229/
├── plan.md
└── spec.md
```

### Source Code (repository root)

```text
common/pkg/server/
├── server.go          # LifecycleHookTimeoutSeconds (30s), DefaultLifecycleHookHandlerTimeout (25s), AddHandlers, withTimeout failure enforcement
└── server_test.go     # Timeout hierarchy test, AddHandlers deadline test, all-5 lifecycle hooks timeout + Success/RetryAfter override tests

pkg/handlers/lifecycle/addons/
├── helmaddon.go       # const defaultWaitInterval (2s) & defaultWaitTimeout (20s)
└── helmaddon_test.go  # Asserts defaultWaitTimeout < server.DefaultLifecycleHookHandlerTimeout

pkg/handlers/lifecycle/cni/cilium/
├── handler.go                   # const defaultWaitTimeout = 20s
├── handler_test.go              # Asserts defaultWaitTimeout < server.DefaultLifecycleHookHandlerTimeout
└── handler_integration_test.go  # Restores waitTimeout via defer in test
```

---

## Tasks

### T1 — Enforce `ResponseStatusFailure` on `withTimeout` expiry and cover `AddHandlers` + all 5 lifecycle hooks

**Files:**

- Modify: `common/pkg/server/server_test.go`
- Modify: `common/pkg/server/server.go`

**Steps:**

- [x] **Step 1 (Red):** Add failing tests in `common/pkg/server/server_test.go`:
  - Assert `DefaultLifecycleHookHandlerTimeout < time.Duration(LifecycleHookTimeoutSeconds)*time.Second`.
  - Exercise `AddHandlers(ws, stub)` directly over HTTPS to verify lifecycle handlers receive a context deadline within `(20s, DefaultLifecycleHookHandlerTimeout]` while mutation handlers (`DiscoverVariables`) have no `DefaultLifecycleHookHandlerTimeout` deadline.
  - Exercise all 5 lifecycle hook endpoints (`bcc`, `acpi`, `bcu`, `acpu`, `bcd`) when handlers block past `handlerTimeout`, covering:
    - handler setting explicit `ResponseStatusFailure` + custom message (preserved),
    - handler leaving status unset or setting `ResponseStatusSuccess` (overridden to `ResponseStatusFailure`),
    - `BeforeClusterDelete` setting `ResponseStatusSuccess`, `RetryAfterSeconds: 5`, and a message after `<-ctx.Done()` (overridden to `ResponseStatusFailure`, `RetryAfterSeconds: 0`, and message preserving existing context).
- [x] **Step 2:** Run `devbox run -- go test -C common ./pkg/server/ -count=1` and confirm tests fail on the unguarded `withTimeout`.
- [x] **Step 3 (Green):** Update `withTimeout` in `common/pkg/server/server.go` so when `timeoutCtx.Err() != nil && resp.GetStatus() != runtimehooksv1.ResponseStatusFailure`, it sets `ResponseStatusFailure`, clears `RetryAfterSeconds` if `resp` implements `runtimehooksv1.RetryResponseObject`, and formats `"lifecycle hook timed out after %s: %v"` (appending `" (%s)"` when `resp.GetMessage() != ""`).
- [x] **Step 4:** Re-run `devbox run -- go test -C common ./pkg/server/ -count=1 -race` and confirm PASS.

**Completion Criteria:** All `common/pkg/server` tests pass with `-race`.

---

### T2 — Align addon & Cilium waiter constants, comments, and unit test placement

**Files:**

- Modify: `pkg/handlers/lifecycle/addons/helmaddon_test.go`
- Modify: `pkg/handlers/lifecycle/addons/helmaddon.go`
- Create: `pkg/handlers/lifecycle/cni/cilium/handler_test.go`
- Modify: `pkg/handlers/lifecycle/cni/cilium/template_test.go` (restore to `origin/main`)

**Steps:**

- [x] **Step 1 (Red/Test):**
  - Update `pkg/handlers/lifecycle/addons/helmaddon_test.go` to assert `assert.Less(t, defaultWaitTimeout, server.DefaultLifecycleHookHandlerTimeout)`.
  - Move `TestDefaultWaitTimeoutFitsWithinLifecycleHookTimeout` from `pkg/handlers/lifecycle/cni/cilium/template_test.go` into `pkg/handlers/lifecycle/cni/cilium/handler_test.go` (with 2026 license header) and assert `assert.Less(t, defaultWaitTimeout, server.DefaultLifecycleHookHandlerTimeout)`.
- [x] **Step 2 (Green/Refactor):**
  - Change `defaultWaitInterval` and `defaultWaitTimeout` in `pkg/handlers/lifecycle/addons/helmaddon.go` from `var` to `const`, and update the comment to reference `server.DefaultLifecycleHookHandlerTimeout` (`25s`) for single-waiter polls while noting `withTimeout` bounds multi-step handlers.
- [x] **Step 3:** Run unit tests for `pkg/handlers/lifecycle/addons` and `pkg/handlers/lifecycle/cni/cilium` (plus envtest integration test for `cilium`).

**Completion Criteria:** Unit and integration tests pass; `template_test.go` has zero diff against `origin/main`.

---

### T3 — Full verification, signed commit, and PR #1804 update

**Steps:**

- [x] **Step 1:** Run `make lint`, `make pre-commit`, and unit/integration tests across `common/` and root modules via `devbox run --`.
- [x] **Step 2:** Squash branch commits onto `origin/main` into a single signed commit `fix: [NCN-120229] Set lifecycle hook timeout to 30s` and verify `gpgsig` header on `HEAD`.
- [x] **Step 3:** Push `jimmi/lifecycle-hook-timeouts-5091` with `--force-with-lease`, retarget PR `#1804` base to `main`, remove `stacked` label and `#1803` dependency notes, and update PR `#1804` title and body to reference `NCN-120229`.

**Completion Criteria:** Clean `git status`, signed commit verified, PR `#1804` targets `main` independently of `#1803`.
