<!--
 Copyright 2026 Nutanix. All rights reserved.
 SPDX-License-Identifier: Apache-2.0
 -->

# Implementation Plan: Explicit Opt-in Multus Meta-CNI Addon with Brownfield Support

**Branch**: `jimmi/ncn-114516-opt-in-multus-e555` | **Date**: 2026-12-03 | **Spec**: [spec.md](./spec.md) | **Jira**: [NCN-114516](https://jira.nutanix.com/browse/NCN-114516)

## Summary

Make Multus explicitly opt-in at `clusterConfig.addons.cni.multus` across AWS, Docker, EKS, and Nutanix by extracting `GenericCNI` in `api/v1alpha1/addon_types.go` and defining `Multus` with inlined `AddonConfig` (`values.sourceRef`). Reconcile Multus on greenfield clusters only when `addons.cni.multus` is set, while continuing to reconcile pre-existing active `multus-<cluster-uuid>` `HelmChartProxy` resources on brownfield Nutanix and EKS clusters without mutating `Cluster.spec`. Preserve both `daemonConfig.readinessIndicatorFile` and `resources.limits.memory: null` when operators supply partial `values.sourceRef` `ConfigMap` overrides, wire the missing `--cni.multus.helm-addon.default-values-template-configmap-name` flag and remove ignored `volumes`/`volumeMounts` from `addons/cni/multus/values-template.yaml`, guard day-2 `addons.cni.multus` removal and Cilium `cni.exclusive: false` compatibility across both webhook admission and `CiliumCNI` runtime reconciliation, verify opt-in and opt-out in e2e via boot-time template injection on `topology-cilium-helm-addon`, and document everything in `docs/content/addons/cni.md`.

## Technical Context

**Language/Version**: Go (per root `go.mod` and `api/go.mod`)
**Primary Dependencies**: `sigs.k8s.io/controller-runtime`, `sigs.k8s.io/cluster-api`, `sigs.k8s.io/yaml`, `gopkg.in/yaml.v3` (test template helper), `github.com/stretchr/testify`, `github.com/onsi/ginkgo/v2`, `github.com/onsi/gomega`
**Storage**: Kubernetes CRDs (`Cluster`, `HelmChartProxy`, `ConfigMap`)
**Testing**: `testify` unit tests + Ginkgo/Gomega `envtest` suites + CAPI e2e helpers
**Target Platform**: Kubernetes management cluster (CAREN runtime extension server & webhooks)
**Project Type**: Multi-module Go repository (`api/`, `common/`, root) + Helm chart + Hugo docs
**Constraints**: Zero topology mutation `GeneratePatches` output changes or handler version bumps; zero `Cluster.spec` mutations on brownfield clusters; quick-start examples remain opt-in (`multus` omitted); zero new Go dependencies

## Constitution Check

| Principle | Status | Notes |
| --- | --- | --- |
| I. API-First | Pass | `GenericCNI` and `Multus` live in `api/v1alpha1/addon_types.go` with kubebuilder markers only; no business logic in `api/`. |
| II. Handler-per-Provider | Pass | Lifecycle and webhook logic stays in `pkg/handlers/lifecycle/cni/` and `pkg/webhook/cluster/` with no cross-provider handler imports. |
| III. Library-First | Pass | `cmd/` unchanged; flag wiring stays in `pkg/handlers/lifecycle/handlers.go`. |
| IV. Tests Required | Pass | TDD unit tests (`testify`), `envtest` webhook/handler tests (`Ginkgo`/`Gomega`), and e2e template injection + readiness/absence assertions. |
| V. Code Style | Pass | Mandatory CAPI import aliases (`clusterv1`, `runtimehooksv1`, `crsv1`), 120-char line limit, `golangci-lint` + `kube-api-linter`. |
| VI. Dependency Management | Pass | Zero `go.mod` dependency additions. |
| VII. Handler Version Safety | Pass | Lifecycle handler and Cluster admission webhooks only; `GeneratePatches` output unchanged across all mutation handlers. |
| VIII. Handler Documentation | Pass | `docs/content/addons/cni.md` updated in the same PR. |

## Project Structure

### Documentation (this feature)

```text
.specify/features/NCN-114516/
├── spec.md
└── plan.md
```

### Source Code (repository root)

```text
api/v1alpha1/
├── addon_types.go                      # MODIFY: extract GenericCNI, add Multus (inlined AddonConfig), inline GenericCNI into CNI and NutanixCNI
├── zz_generated.deepcopy.go            # GENERATED via make go-generate
└── crds/*.yaml                         # GENERATED via make go-generate

charts/cluster-api-runtime-extensions-nutanix/
├── addons/cni/multus/
│   └── values-template.yaml            # MODIFY: remove ignored volumes and volumeMounts blocks
└── templates/
    └── deployment.yaml                 # MODIFY: pass --cni.multus.helm-addon.default-values-template-configmap-name

pkg/handlers/lifecycle/
├── handlers.go                         # MODIFY: wire h.multusConfig.AddFlags("cni.multus", flagSet)
├── handlers_test.go                    # CREATE: testify unit + helm template tests for cni.multus flag wiring
└── cni/
    ├── cluster.go                      # MODIFY: add shared Multus HCP key, brownfield provider check, and active-Multus helpers
    ├── cluster_test.go                 # MODIFY: add testify unit tests for Multus state helpers
    ├── variables_test.go               # MODIFY: add AWS/Docker/EKS/Nutanix DiscoverVariables tests for Multus
    ├── cilium/
    │   ├── handler.go                  # MODIFY: use exported TemplateValues and enforce cni.exclusive: false when Multus is active
    │   ├── template.go                 # MODIFY: export TemplateValues and ValidateNonExclusiveCNIForMultus
    │   └── template_test.go            # MODIFY: add testify unit tests for ValidateNonExclusiveCNIForMultus
    ├── multus/
    │   ├── doc.go                      # MODIFY: document explicit opt-in and brownfield support
    │   ├── handler.go                  # MODIFY: all-provider opt-in, brownfield Nutanix/EKS HCP reconciliation, custom values.sourceRef + OwnerRef
    │   ├── template.go                 # MODIFY: render Go template and preserve readinessIndicatorFile + resources.limits.memory: null defaults on custom values
    │   └── handler_test.go             # CREATE: testify unit tests for greenfield, brownfield, custom values merging, and error cases
    └── nutanixflow/
        └── handler_test.go             # MODIFY: update v1alpha1.CNI composite literals for GenericCNI

pkg/webhook/cluster/
├── validator.go                            # MODIFY: register NewMultusValidator in NewValidator()
├── multus_validator.go                     # CREATE: deny day-2 removal of addons.cni.multus while active multus-<uuid> HCP exists
├── multus_validator_test.go                # CREATE: Ginkgo specs (unit + envtest) for day-2 removal guard
├── cilium_configuration_validator.go       # MODIFY: reuse cilium.TemplateValues + cilium.ValidateNonExclusiveCNIForMultus; check cni.IsMultusActive & skip CRS
└── cilium_configuration_validator_test.go  # MODIFY: Ginkgo specs for explicit + brownfield Multus, default Cilium template vars, and CRS skip

test/framework/oidc/
├── multus.go                           # CREATE: EnableMultusInClusterTemplate YAML AST helper for boot-time e2e injection
└── multus_test.go                      # CREATE: unit tests across AWS, Docker, and Nutanix quick-start templates

test/e2e/
├── cni_helpers.go                      # MODIFY: wait for multus when CNI.Multus != nil; assert absent when CNI.Multus == nil
├── ownerreference_helpers.go           # MODIFY: allow clusterOwner on ConfigMap in KubernetesReferenceAssertions
└── quick_start_test.go                 # MODIFY: inject Multus into topology-cilium-helm-addon template at cluster creation time

docs/content/addons/
└── cni.md                              # MODIFY: document Multus opt-in, custom values defaults, Cilium cni.exclusive: false, brownfield upgrades, and day-2 removal
```

## Tasks

### T1 — API Types (`GenericCNI`, `Multus`) and `DiscoverVariables` Schema Validation

**Files**:

- Modify: `pkg/handlers/lifecycle/cni/variables_test.go`
- Modify: `pkg/handlers/lifecycle/cni/nutanixflow/handler_test.go`
- Modify: `api/v1alpha1/addon_types.go`
- Regenerate: `api/v1alpha1/zz_generated.deepcopy.go`, `api/v1alpha1/crds/*.yaml`

**Steps**:

- [ ] **Step 1 (Red)**: Update `pkg/handlers/lifecycle/cni/variables_test.go` with `TestVariableValidation_EKS` and Multus cases (`Multus: &v1alpha1.Multus{}`, custom `Values.SourceRef`, invalid `Values.SourceRef.Kind` / empty `Name` expecting error, plus `Flow` + `Multus` on Nutanix), and update `nutanixflow/handler_test.go` literals for `GenericCNI`. Confirm `go test ./pkg/handlers/lifecycle/cni/` fails before API types exist.
- [ ] **Step 2 (Green)**: Extract `GenericCNI` and define `Multus` (inlined `AddonConfig`, no `Strategy`) in `api/v1alpha1/addon_types.go`; inline `GenericCNI` into `CNI` and `NutanixCNI`.
- [ ] **Step 3**: Run `make go-generate` and verify CRDs and deepcopy regenerate cleanly with zero changes outside `api/v1alpha1/`.
- [ ] **Step 4**: Run `(cd api && go test ./...)` and `go test ./pkg/handlers/lifecycle/cni/ ./pkg/handlers/lifecycle/cni/nutanixflow/` and confirm pass (`FR-001`, `FR-002`, `SC-001`).

---

### T2 — Shared Multus State Helpers, Chart Cleanup, Flag Wiring, and `MultusHandler`

**Files**:

- Modify: `charts/cluster-api-runtime-extensions-nutanix/addons/cni/multus/values-template.yaml`
- Modify: `charts/cluster-api-runtime-extensions-nutanix/templates/deployment.yaml`
- Modify: `pkg/handlers/lifecycle/handlers.go`
- Create: `pkg/handlers/lifecycle/handlers_test.go`
- Modify: `pkg/handlers/lifecycle/cni/cluster.go`
- Modify: `pkg/handlers/lifecycle/cni/cluster_test.go`
- Modify: `pkg/handlers/lifecycle/cni/multus/doc.go`
- Modify: `pkg/handlers/lifecycle/cni/multus/template.go`
- Modify: `pkg/handlers/lifecycle/cni/multus/handler.go`
- Create: `pkg/handlers/lifecycle/cni/multus/handler_test.go`

**Steps**:

- [ ] **Step 1 (Red)**: Write failing `testify` unit tests in:
  - `pkg/handlers/lifecycle/handlers_test.go`: `--cni.multus.helm-addon.default-values-template-configmap-name` flag registration and `helm template` rendering of `templates/deployment.yaml`.
  - `pkg/handlers/lifecycle/cni/cluster_test.go`: `SupportsBrownfieldImplicitMultus`, `MultusHelmChartProxyKey`, `HasActiveMultusHelmChartProxy` (not found, active, deleting with `DeletionTimestamp`, client error), and `IsMultusActive`.
  - `pkg/handlers/lifecycle/cni/multus/handler_test.go`: greenfield opt-in across AWS/Docker/EKS/Nutanix (`Cilium`, `Calico`, `Flow`), greenfield opt-out across all providers (including Nutanix/EKS), brownfield Nutanix/EKS upgrade reconciliation without mutating `Cluster.spec`, brownfield non-reconciliation on AWS/Docker or deleting `HelmChartProxy`, brownfield adoption of explicit `cni.multus`, custom `values.sourceRef` preserving both `daemonConfig.readinessIndicatorFile` and `resources.limits.memory: null` while respecting explicit overrides (including `readinessIndicatorFile: ""` and explicit `memory: 512Mi`), Cluster `OwnerReference` attachment, and error cases.
- [ ] **Step 2 (Green)**:
  - Remove ignored `volumes` and `volumeMounts` blocks from `charts/cluster-api-runtime-extensions-nutanix/addons/cni/multus/values-template.yaml`.
  - Wire `h.multusConfig.AddFlags("cni.multus", flagSet)` in `pkg/handlers/lifecycle/handlers.go` and `--cni.multus.helm-addon.default-values-template-configmap-name` in `charts/cluster-api-runtime-extensions-nutanix/templates/deployment.yaml`.
  - Implement shared state helpers in `pkg/handlers/lifecycle/cni/cluster.go`.
  - Implement `templateValuesFunc` + default merging (`readinessIndicatorFile` and `resources.limits.memory: null`) in `pkg/handlers/lifecycle/cni/multus/template.go`, and update `pkg/handlers/lifecycle/cni/multus/handler.go` + `doc.go`.
- [ ] **Step 3**: Run `go test -race ./pkg/handlers/lifecycle ./pkg/handlers/lifecycle/addons ./pkg/handlers/lifecycle/cni/...` (`FR-004`–`FR-008`, `SC-002`).

---

### T3 — Day-2 `MultusValidator` and Cilium `cni.exclusive: false` Webhook + Runtime Safeguards

**Files**:

- Modify: `pkg/handlers/lifecycle/cni/cilium/template.go`
- Modify: `pkg/handlers/lifecycle/cni/cilium/template_test.go`
- Modify: `pkg/handlers/lifecycle/cni/cilium/handler.go`
- Modify: `pkg/handlers/lifecycle/cni/cilium/handler_integration_test.go`
- Create: `pkg/webhook/cluster/multus_validator.go`
- Create: `pkg/webhook/cluster/multus_validator_test.go`
- Modify: `pkg/webhook/cluster/cilium_configuration_validator.go`
- Modify: `pkg/webhook/cluster/cilium_configuration_validator_test.go`
- Modify: `pkg/webhook/cluster/validator.go`

**Steps**:

- [ ] **Step 1 (Red)**: Write failing tests in:
  - `pkg/handlers/lifecycle/cni/cilium/template_test.go` and `handler_integration_test.go`: `ValidateNonExclusiveCNIForMultus` and runtime `CiliumCNI.AfterControlPlaneInitialized` failure when custom Cilium values omit `cni.exclusive: false` alongside active Multus (both explicit and brownfield).
  - `pkg/webhook/cluster/multus_validator_test.go`: `Create` / `Delete` allowed, `Update` keeping `multus` allowed, brownfield `nil -> nil` allowed even with active `HelmChartProxy`, `non-nil -> nil` denied when active `multus-<uuid>` `HelmChartProxy` exists, `non-nil -> nil` allowed when `HelmChartProxy` is absent or has non-zero `DeletionTimestamp`, and malformed `oldCluster` allowed.
  - `pkg/webhook/cluster/cilium_configuration_validator_test.go`: explicit `cni.multus != nil` and brownfield Nutanix/EKS active `multus-<uuid>` `HelmChartProxy` requiring `cni.exclusive: false` (regardless of `kubeProxy.mode` or `SkipCiliumKubeProxyReplacementValidation`), custom Cilium `ConfigMap` using `.Provider` and `.EnableKubeProxyReplacement` (CAREN default Cilium template) succeeding, and `cni.strategy: ClusterResourceSet` skipped.
- [ ] **Step 2 (Green)**:
  - Export `TemplateValues` and `ValidateNonExclusiveCNIForMultus` in `pkg/handlers/lifecycle/cni/cilium/template.go` and wire runtime validation into `pkg/handlers/lifecycle/cni/cilium/handler.go`.
  - Implement `pkg/webhook/cluster/multus_validator.go` and register in `pkg/webhook/cluster/validator.go`.
  - Update `pkg/webhook/cluster/cilium_configuration_validator.go` to call `cilium.TemplateValues`, `cilium.ValidateNonExclusiveCNIForMultus`, and `cni.IsMultusActive`, skipping `AddonStrategyClusterResourceSet`.
- [ ] **Step 3**: Run `envtest`-backed `go test -race ./pkg/handlers/lifecycle/cni/cilium/... ./pkg/webhook/cluster/...` (`FR-009`, `FR-010`, `SC-002`).

---

### T4 — E2E Opt-in/Opt-out Coverage, Owner-Reference Support, and User Documentation

**Files**:

- Create: `test/framework/oidc/multus.go`
- Create: `test/framework/oidc/multus_test.go`
- Modify: `test/e2e/ownerreference_helpers.go`
- Modify: `test/e2e/cni_helpers.go`
- Modify: `test/e2e/quick_start_test.go`
- Modify: `docs/content/addons/cni.md`

**Steps**:

- [ ] **Step 1 (Red)**: Write unit tests in `test/framework/oidc/multus_test.go` verifying `EnableMultusInClusterTemplate` injects `addons.cni.multus: {}` cleanly across AWS, Docker, and Nutanix quick-start templates and composes additively with `EnableAuthenticationInClusterTemplate` and `EnableServiceAccountIssuerInClusterTemplate`.
- [ ] **Step 2 (Green)**:
  - Implement `EnableMultusInClusterTemplate` in `test/framework/oidc/multus.go`.
  - Update `test/e2e/ownerreference_helpers.go` (`KubernetesReferenceAssertions[configMapKind]`), `test/e2e/cni_helpers.go` (`waitForMultusToBeReadyInWorkloadCluster` and `assertMultusNotDeployedInWorkloadCluster`), and `test/e2e/quick_start_test.go` (`enableMultusInFlavorTemplate` on `topology-cilium-helm-addon`).
  - Document Multus opt-in, custom `values.sourceRef` defaults (`readinessIndicatorFile` and `resources.limits.memory: null`), Cilium `cni.exclusive: false`, brownfield Nutanix/EKS upgrades, and day-2 removal in `docs/content/addons/cni.md`.
- [ ] **Step 3**: Run `go test -race ./test/framework/oidc/...`, `go test -tags=e2e -run=^$ ./test/e2e/...`, and `markdownlint docs/content/addons/cni.md` (`FR-003`, `FR-011`, `FR-012`, `SC-004`).

---

### T5 — Full Verification, Audit, Commit, Push, and Pull Request

**Steps**:

- [ ] **Step 1**: Run `make go-generate`, `make examples.sync`, `make chart-docs`, `make lint`, full `envtest`-backed `go test -race` across `root`, `api`, and `common` modules, `helm template ... | yamllint --strict -c charts/lintconf.yaml -`, and markdownlint/license checks.
- [ ] **Step 2**: Audit `git diff origin/main` against `FR-001`–`FR-013` and `SC-001`–`SC-004`, confirming zero edits under `pkg/handlers/*/mutation/` and zero `multus` entries in `examples/capi-quick-start/`.
- [ ] **Step 3**: Push `jimmi/ncn-114516-opt-in-multus-e555` and create the pull request via `ManagePullRequest`.
