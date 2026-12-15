<!--
 Copyright 2026 Nutanix. All rights reserved.
 SPDX-License-Identifier: Apache-2.0
 -->

# NCN-101362 plan: vSphere provider in CAREN

## Implementation

1. Vendor CAPV `api/govmomi/v1beta2` at v1.17.0 via `hack/third-party/capv`, with
   `replace sigs.k8s.io/cluster-api/api => sigs.k8s.io/cluster-api/api v1.14.3`.
   Register it in `make/apis.mk` and export `CAPV_VERSION` from `make/clusterctl.mk`.
2. Add vSphere API types under `api/v1alpha1/` only. Do not touch `api/variables/`.
3. Add variable handlers, `vsphereClusterv7configpatch`, and `vsphereWorkerv7configpatch`,
   reusing generic mutators and kube-vip.
4. Add `UsesCARENVSphereVariables`, the `BeforeClusterCreate` credentials claim, and the
   vSphere CPI lifecycle provider. Dispatch it only after the ClusterClass opt-in.
5. Render ClusterClass `vsphere-quick-start` from CAPV's `clusterclass-template.yaml`,
   with the Nutanix CIS and STIG patches and a scheduler initialize patch.
6. Add a CAREN-written workload example, chart values, the `vsphere-cpi` 1.36.0 addon, and docs.

## Tests

Variable validation, patch generation, CPI builders, CPI apply/upgrade, credentials claim,
CCM dispatch, and the addon values harness, as named in the spec.

## Out of scope

Pre-provisioned infrastructure, the NKP CLI, CSI, and a vCenter e2e job.
