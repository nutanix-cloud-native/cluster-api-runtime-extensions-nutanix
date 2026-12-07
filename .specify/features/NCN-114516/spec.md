<!--
 Copyright 2026 Nutanix. All rights reserved.
 SPDX-License-Identifier: Apache-2.0
 -->

# Feature Specification: Explicit Opt-in Multus Meta-CNI Addon with Brownfield Support

**Jira Ticket**: [NCN-114516](https://jira.nutanix.com/browse/NCN-114516)
**Feature Branch**: `jimmi/ncn-114516-opt-in-multus-e555`
**Created**: 2026-12-03
**Status**: Approved
**Input**: Make Multus explicitly opt-in under `clusterConfig.addons.cni.multus` across all providers while supporting brownfield Nutanix and EKS clusters that already have implicit Multus deployments.

## Background

Prior to this feature, `MultusHandler` (`pkg/handlers/lifecycle/cni/multus/`) implicitly deployed the `multus` Helm chart via Cluster API Add-on Provider for Helm (CAAPH) on every Nutanix and EKS cluster whenever `clusterConfig.addons.cni` was configured, with no representation in the ClusterClass variable schema:

- Greenfield Nutanix and EKS clusters could not opt out of Multus, forcing every node to run a privileged, `hostNetwork`, `hostPID`, `/hostroot`-mounting meta-CNI daemon even when workloads did not use secondary network interfaces.
- Operators could not supply per-cluster Helm value overrides (`nodeSelector`, `tolerations`, `daemonConfig.logLevel`, or custom `resources`) that survive Kubernetes version upgrades.
- AWS and Docker clusters could not opt in to Multus, preventing provider-consistent configuration and fast `provider:Docker` end-to-end test coverage.
- Existing (brownfield) Nutanix and EKS clusters already have an active `HelmChartProxy` named `multus-<cluster-uuid>` with no `multus` field in `Cluster.spec`. Mutating `Cluster.spec` on upgrade would cause GitOps `OutOfSync` drift, while dropping reconciliation would strand active brownfield Multus installations on unupgraded chart versions.
- `MultusConfig.AddFlags` was never wired into `lifecycle.Handlers.AddFlags` or the Helm chart `Deployment`, and `charts/cluster-api-runtime-extensions-nutanix/addons/cni/multus/values-template.yaml` retained unused `volumes` and `volumeMounts` blocks ignored by `multus:0.1.1`.

## User Scenarios & Testing

### User Story 1 - Greenfield clusters explicitly opt in to Multus across any provider (Priority: P1)

An operator provisions a new Cluster on AWS, Docker, EKS, or Nutanix. By default (including in generated quick-start manifests), `clusterConfig.addons.cni.multus` is omitted and Multus is **not** deployed. When the operator sets `clusterConfig.addons.cni.multus: {}`, CAREN deploys Multus via CAAPH (`HelmAddon`) configured with the primary CNI's readiness socket path (`Cilium`, `Calico`, or `Flow`).

**Why this priority**: Core requirement of [NCN-114516](https://jira.nutanix.com/browse/NCN-114516) — Multus must be strictly opt-in for new clusters across all providers rather than implicitly deployed or pre-enabled in quick-start templates.

**Independent Test**: Validate `ClusterConfig` variable discovery across AWS, Docker, EKS, and Nutanix schemas with and without `addons.cni.multus`, and verify `MultusHandler` creates `HelmChartProxy` `multus-<cluster-uuid>` on new clusters if and only if `addons.cni.multus` is set.

**Acceptance Scenarios**:

1. **Given** a new Cluster on AWS, Docker, EKS, or Nutanix with `clusterConfig.addons.cni` set and `cni.multus` omitted, **When** `AfterControlPlaneInitialized` runs, **Then** `MultusHandler` skips deployment and no `multus-<cluster-uuid>` `HelmChartProxy` is created.
2. **Given** a new Cluster on AWS, Docker, EKS, or Nutanix with `clusterConfig.addons.cni` set and `cni.multus: {}` configured, **When** `AfterControlPlaneInitialized` runs, **Then** `MultusHandler` deploys `HelmChartProxy` `multus-<cluster-uuid>` using the default Multus values template rendered with the primary CNI's readiness socket path.
3. **Given** any generated quick-start Cluster manifest in `examples/capi-quick-start/`, **When** inspecting `clusterConfig.addons.cni`, **Then** `multus` is omitted so quick-start clusters stay opt-in by default.

---

### User Story 2 - Brownfield Nutanix and EKS clusters with implicit Multus continue upgrading seamlessly (Priority: P1)

An operator upgrades CAREN on a management cluster managing existing Nutanix and EKS workload clusters where an earlier CAREN release implicitly created `HelmChartProxy` `multus-<cluster-uuid>`, while `clusterConfig.addons.cni.multus` remains unset in `Cluster.spec`. Upgrading CAREN causes zero Machine rollouts and zero `Cluster.spec` mutations, and subsequent `BeforeClusterUpgrade` (or `AfterControlPlaneInitialized`) hooks continue reconciling the existing `multus-<cluster-uuid>` `HelmChartProxy` with the default configuration.

**Why this priority**: Constitution Principle VII (no silent rollouts and non-disruptive CAREN upgrades) and backwards compatibility for brownfield clusters.

**Independent Test**: Run `MultusHandler.BeforeClusterUpgrade` against a Nutanix or EKS Cluster with `cni.multus == nil` and an active `multus-<cluster-uuid>` `HelmChartProxy`; verify the `HelmChartProxy` is reconciled to the current chart version and default values without mutating `Cluster.spec`. Verify AWS and Docker clusters with `cni.multus == nil` never trigger brownfield reconciliation.

**Acceptance Scenarios**:

1. **Given** a brownfield Nutanix or EKS Cluster where `cni.multus` is unset and an active (non-deleting) `HelmChartProxy` `multus-<cluster-uuid>` exists in `cluster.Namespace`, **When** `BeforeClusterUpgrade` or `AfterControlPlaneInitialized` runs, **Then** `MultusHandler` logs brownfield reconciliation and updates `multus-<cluster-uuid>` using the default values template without modifying `Cluster.spec`.
2. **Given** a brownfield Nutanix or EKS Cluster that later sets `cni.multus: {}` (or `cni.multus.values.sourceRef`) in `Cluster.spec`, **When** reconciled, **Then** `MultusHandler` transitions `multus-<cluster-uuid>` in-place to the explicit configuration without recreating the release.
3. **Given** a brownfield Nutanix or EKS Cluster where the operator deletes `HelmChartProxy` `multus-<cluster-uuid>` to uninstall implicit Multus, **When** `BeforeClusterUpgrade` subsequently runs with `cni.multus` unset, **Then** `MultusHandler` sees `NotFound` (or a non-zero `DeletionTimestamp`) and does not recreate Multus.
4. **Given** any existing Cluster across all providers, **When** CAREN is upgraded, **Then** no topology mutation handler `GeneratePatches` output changes and no handler version bump is required.

---

### User Story 3 - Customize Multus Helm values via `values.sourceRef` ConfigMap without losing operational defaults (Priority: P1)

An operator wants to restrict Multus to specific worker pools (`nodeSelector` / `tolerations`), adjust CPU requests/limits, or lower log verbosity (`daemonConfig.logLevel: error`) by referencing a `ConfigMap` in `cluster.Namespace` via `clusterConfig.addons.cni.multus.values.sourceRef`. Partial overrides preserve CAREN's two critical operational defaults — primary-CNI socket readiness (`daemonConfig.readinessIndicatorFile`) and unbounded memory limits (`resources.limits.memory: null`, preventing pod thundering-herd OOMKills from [#1623](https://github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pull/1623)) — unless the operator explicitly overrides those keys.

**Why this priority**: Enables safe per-cluster Multus customization that survives upgrades without exposing chart-specific fields in CAREN's CRD API or re-introducing `256Mi` OOMKills.

**Independent Test**: Configure `cni.multus.values.sourceRef` pointing to a `ConfigMap` setting `nodeSelector` and `daemonConfig.logLevel: error` (omitting `readinessIndicatorFile` and `resources.limits.memory`). Verify `MultusHandler` sets the Cluster `OwnerReference` on the `ConfigMap` and produces a `ValuesTemplate` containing user fields plus `daemonConfig.readinessIndicatorFile` and `resources.limits.memory: null`.

**Acceptance Scenarios**:

1. **Given** `cni.multus.values.sourceRef` references a `ConfigMap` in `cluster.Namespace` omitting `daemonConfig.readinessIndicatorFile` and `resources.limits.memory`, **When** `MultusHandler` renders values, **Then** `HelmChartProxy.Spec.ValuesTemplate` preserves all user keys, sets `daemonConfig.readinessIndicatorFile` to the primary CNI's socket path, sets `resources.limits.memory: null`, and attaches a Cluster `OwnerReference` to the `ConfigMap`.
2. **Given** `cni.multus.values.sourceRef` explicitly sets `daemonConfig.readinessIndicatorFile` (either a custom socket path or `""` to disable socket waiting) or explicitly sets `resources.limits.memory` (e.g. `512Mi`), **When** `MultusHandler` renders values, **Then** the operator's explicit values are preserved.
3. **Given** `cni.multus.values.sourceRef` is omitted, **When** `MultusHandler` renders values, **Then** it renders `default-multus-values-template` (configurable via `--cni.multus.helm-addon.default-values-template-configmap-name`) verbatim.

---

### User Story 4 - Guard day-2 removal and Cilium `cni.exclusive: false` compatibility (Priority: P2)

Operators receive clear, fail-fast validation when combining Multus with incompatible custom Cilium values or when attempting to remove `addons.cni.multus` from `Cluster.spec` while `HelmChartProxy` `multus-<cluster-uuid>` is still installed.

**Why this priority**: Upstream Cilium defaults `cni.exclusive` to `true`, which overwrites `/etc/cni/net.d/00-multus.conf` and breaks secondary networking; silently ignoring day-2 `addons.cni.multus` removal would leave an orphaned, unpatched CNI daemon running on cluster nodes while `Cluster.spec` reports Multus absent.

**Independent Test**: Verify `/validate-cluster` denies custom Cilium `ConfigMap`s lacking `cni.exclusive: false` whenever Multus is active (explicitly via `cni.multus` or implicitly via brownfield `multus-<cluster-uuid>` `HelmChartProxy`), supports `.Provider` and `.EnableKubeProxyReplacement` template variables in custom Cilium `ConfigMap`s, enforces the same check at runtime in `CiliumCNI`, and denies `Cluster` updates that remove `cni.multus` while an active `multus-<cluster-uuid>` `HelmChartProxy` exists.

**Acceptance Scenarios**:

1. **Given** a Cluster (explicit `cni.multus != nil` or brownfield Nutanix/EKS with active `multus-<cluster-uuid>` `HelmChartProxy`) using Cilium (`HelmAddon`) with custom `cni.values.sourceRef`, **When** `values.yaml` omits `cni.exclusive: false` or sets `cni.exclusive: true`, **Then** both `/validate-cluster` admission and `CiliumCNI` runtime reconciliation reject the configuration with a message naming the `ConfigMap` and `'cni.exclusive: false'`.
2. **Given** a custom Cilium `ConfigMap` derived from CAREN's default Cilium template (referencing `.Provider`, `.EnableKubeProxyReplacement`, and `.ControlPlaneEndpoint`) with `cni.exclusive: false`, **When** `/validate-cluster` validates the Cluster with Multus active, **Then** template rendering succeeds and admission is allowed.
3. **Given** an opted-in Cluster (`oldCluster.addons.cni.multus != nil`) with an active `HelmChartProxy` `multus-<cluster-uuid>`, **When** an operator updates `Cluster` to remove `addons.cni.multus` without first deleting `multus-<cluster-uuid>`, **Then** `/validate-cluster` denies the update with remediation instructions; once `multus-<cluster-uuid>` is deleted (or deleting), removing `addons.cni.multus` is allowed.

---

### Edge Cases

- **`addons.cni` omitted**: Structural nesting under `addons.cni.multus` prevents setting `multus` without a primary CNI in OpenAPI; at runtime `MultusHandler` skips cleanly when `addons.cni` is absent.
- **Primary CNI using `ClusterResourceSet` strategy**: `cni.strategy: ClusterResourceSet` with `cni.multus: {}` is valid (CAREN's CRS Cilium manifest already sets `"cni-exclusive": "false"`). `AdvancedCiliumConfigurationValidator` skips `cni.values.sourceRef` checks when `cni.strategy == ClusterResourceSet` because `CiliumCNI` ignores `values.sourceRef` in CRS mode.
- **GitOps apply ordering (`ConfigMap` created after `Cluster` or edited in-place)**: Admission allows a missing Cilium `ConfigMap` at `Cluster` creation time, and `CiliumCNI` enforces `cni.exclusive: false` at runtime before applying the Cilium `HelmChartProxy`.
- **Missing or malformed Multus `ConfigMap`**: Missing `ConfigMap` or non-map `daemonConfig` / `resources` / `resources.limits` fails `MultusHandler` (`ResponseStatusFailure`) with a descriptive message so CAPI retries once corrected.
- **Terminating `HelmChartProxy`**: While CAAPH processes its finalizer (`!DeletionTimestamp.IsZero()`), both `MultusHandler` (brownfield check) and `MultusValidator` (day-2 removal check) treat the `HelmChartProxy` as inactive so CAREN neither re-applies onto a deleting resource nor blocks `Cluster` spec cleanup.
- **CAPI owner-reference graph checks**: Custom `ConfigMap`s named `<CLUSTER_NAME>-*-helm-values` receive a `Cluster` `OwnerReference` (`EnsureClusterOwnerReferenceForObject`) so `clusterctl move` migrates them; `test/e2e/ownerreference_helpers.go` accepts `clusterOwner` alongside `clusterResourceSetOwner` for `ConfigMap`s.

## Requirements

### Functional Requirements

- **FR-001**: `api/v1alpha1/addon_types.go` MUST extract shared CNI fields (`Strategy`, `AddonConfig`, `ImagePullCredentials`, and `Multus *Multus`) into `GenericCNI` and inline `GenericCNI` into `CNI` and `NutanixCNI` so `addons.cni.multus` is available on AWS, Docker, EKS, and Nutanix.
- **FR-002**: `api/v1alpha1/addon_types.go` MUST define `Multus` with inlined `AddonConfig` (`values.sourceRef`) and no redundant `Strategy` field, and `make go-generate` MUST regenerate deepcopy functions and all provider CRDs.
- **FR-003**: Quick-start Cluster overlays under `hack/examples/` and generated manifests under `examples/capi-quick-start/` MUST NOT pre-populate `multus`, keeping Multus opt-in by default.
- **FR-004**: When `addons.cni.multus` is non-nil, `MultusHandler` MUST deploy/reconcile `HelmChartProxy` `multus-<cluster-uuid>` on any infrastructure provider, using `default-multus-values-template` when `values.sourceRef` is unset or the referenced `ConfigMap` in `cluster.Namespace` (with Cluster `OwnerReference` ensured) when `values.sourceRef` is set.
- **FR-005**: When `addons.cni.multus` is nil, `MultusHandler` MUST skip on providers that never had implicit Multus (`aws`, `docker`), and on `nutanix` and `eks` MUST reconcile `HelmChartProxy` `multus-<cluster-uuid>` with default values if and only if an active (non-deleting) `multus-<cluster-uuid>` `HelmChartProxy` already exists in `cluster.Namespace`, without mutating `Cluster.spec`.
- **FR-006**: For custom `addons.cni.multus.values.sourceRef` `ConfigMap`s, `MultusHandler` MUST execute Go template expansion with `.ReadinessSocketPath`, inject `daemonConfig.readinessIndicatorFile` (primary CNI socket path) when `readinessIndicatorFile` is absent or `null`, inject `resources.limits.memory: null` when `memory` is absent from `resources.limits`, and preserve any explicit operator values (including `readinessIndicatorFile: ""` or explicit memory limits).
- **FR-007**: `charts/cluster-api-runtime-extensions-nutanix/addons/cni/multus/values-template.yaml` MUST remove the unused `volumes` and `volumeMounts` blocks ignored by `multus:0.1.1`.
- **FR-008**: `lifecycle.Handlers.AddFlags` MUST register `h.multusConfig.AddFlags("cni.multus", flagSet)` and `charts/cluster-api-runtime-extensions-nutanix/templates/deployment.yaml` MUST pass `--cni.multus.helm-addon.default-values-template-configmap-name`.
- **FR-009**: `/validate-cluster` (`MultusValidator`) MUST deny `Cluster` `UPDATE` requests that transition `clusterConfig.addons.cni.multus` from non-nil to nil while an active (non-deleting) `HelmChartProxy` `multus-<cluster-uuid>` exists in `cluster.Namespace`.
- **FR-010**: Both `AdvancedCiliumConfigurationValidator` (sharing `cilium.TemplateValues` with `.Provider`, `.EnableKubeProxyReplacement`, and `.ControlPlaneEndpoint`) and `CiliumCNI` (at runtime) MUST reject custom Cilium `HelmAddon` `values.sourceRef` `ConfigMap`s that do not set `cni.exclusive: false` whenever Multus is active (`cni.multus != nil` or brownfield active `multus-<cluster-uuid>` `HelmChartProxy`).
- **FR-011**: E2E helpers (`test/e2e/cni_helpers.go`, `test/e2e/ownerreference_helpers.go`, `test/e2e/quick_start_test.go`) MUST inject `addons.cni.multus: {}` into `topology-cilium-helm-addon` at cluster creation time to verify Multus readiness (`HelmReleaseProxy` and `kube-system/multus` `DaemonSet`), assert Multus absence across unconfigured flavors, and permit `Cluster`-owned `ConfigMap`s in owner-reference assertions.
- **FR-012**: `docs/content/addons/cni.md` MUST document explicit Multus opt-in, custom `values.sourceRef` behavior (including preserved `readinessIndicatorFile` and `resources.limits.memory: null` defaults and Cilium `cni.exclusive: false`), brownfield Nutanix/EKS implicit Multus upgrade behavior, and the day-2 uninstall sequence.
- **FR-013**: Upgrading CAREN MUST NOT alter any topology mutation handler's `GeneratePatches` output or require a handler version bump.

### Key Entities

- **`GenericCNI`** (`api/v1alpha1/addon_types.go`): Shared CNI fields (`Strategy`, `AddonConfig`, `ImagePullCredentials`, `Multus`) inlined into `CNI` and `NutanixCNI`.
- **`Multus`** (`api/v1alpha1/addon_types.go`): Opt-in Multus configuration at `clusterConfig.addons.cni.multus` holding inlined `AddonConfig` (`values.sourceRef`).
- **`MultusHandler`** (`pkg/handlers/lifecycle/cni/multus/`): Lifecycle hook handler (`AfterControlPlaneInitialized`, `BeforeClusterUpgrade`) managing greenfield opt-in and brownfield Nutanix/EKS `multus-<cluster-uuid>` `HelmChartProxy` reconciliation.
- **`MultusValidator`** (`pkg/webhook/cluster/multus_validator.go`): Cluster admission validator preventing silent day-2 removal of `addons.cni.multus` while `multus-<cluster-uuid>` remains installed.

## Success Criteria

### Measurable Outcomes

- **SC-001**: `DiscoverVariables` validation tests pass across AWS, Docker, EKS, and Nutanix schemas for omitted `multus`, `multus: {}`, and custom `multus.values.sourceRef`, while rejecting invalid `values.sourceRef` inputs.
- **SC-002**: Unit and `envtest` integration suites cover greenfield opt-out across all providers (including Nutanix and EKS), greenfield opt-in across all providers, brownfield Nutanix/EKS upgrade reconciliation and adoption, custom `values.sourceRef` default merging (`readinessIndicatorFile` and `resources.limits.memory: null`), day-2 removal admission denial/allowance, and Cilium `cni.exclusive: false` admission + runtime validation (including `.Provider`/`.EnableKubeProxyReplacement` templates and brownfield Multus).
- **SC-003**: `make go-generate`, `make lint`, `make test`, chart rendering/yamllint, and markdownlint/license checks pass with zero unintended diffs and zero changes to `examples/capi-quick-start/`.
- **SC-004**: `QuickStartSpec` e2e injects `addons.cni.multus: {}` on `topology-cilium-helm-addon` to verify Multus deployment and readiness while verifying Multus absence on remaining flavors.

## Design Decisions

| Decision | Choice | Reason |
| --- | --- | --- |
| Schema path | `clusterConfig.addons.cni.multus` on `GenericCNI` | Multus requires a primary CNI; structural nesting enforces that invariant in OpenAPI across AWS, Docker, EKS, and Nutanix without extra CEL rules. |
| `Multus` fields | Inlined `AddonConfig` only (no `Strategy`) | Multus only supports `HelmAddon`; omitting a single-value `Strategy` matches `NutanixKonnectorAgent`/`Ingress`/`ServiceLoadBalancer` and avoids locking unnecessary fields into `v1alpha1`. |
| Quick-start templates | Omit `multus` by default; inject in e2e on `topology-cilium-helm-addon` | Keeps quick-start manifests genuinely opt-in (no surprise privileged `/hostroot` DaemonSet on AWS/Docker/Nutanix) while testing both opt-in and opt-out in existing CI runs (`NCN-118972`/`NCN-119065` precedent). |
| Brownfield detection | Active `multus-<cluster-uuid>` `HelmChartProxy` on `nutanix`/`eks` when `cni.multus == nil` | Requires zero `Cluster.spec` mutations (no GitOps `OutOfSync`) and zero annotations on `HelmChartProxy` (survives `clusterctl move`). |
| Day-2 removal | Deny removing `cni.multus` in `/validate-cluster` while active `multus-<cluster-uuid>` exists | Prevents silently orphaning an unpatched Multus daemon or overwriting custom values with brownfield defaults; deleting `multus-<cluster-uuid>` first provides a deterministic uninstall path. |
| Custom values defaults | Auto-populate omitted `readinessIndicatorFile` and `resources.limits.memory: null` | Preserves primary-CNI socket ordering and [#1623](https://github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pull/1623) thundering-herd OOM protection on partial overrides while respecting explicit operator overrides. |
