<!--
 Copyright 2026 Nutanix. All rights reserved.
 SPDX-License-Identifier: Apache-2.0
 -->

# NCN-101362 / NCN-116609: CAREN vSphere provider for ClusterClass-based NKP clusters

Type: feature

Jira: NCN-101362 (parent), NCN-116609 (vSphere infrastructure)

## Scope

This spec is the CAREN deliverable of NCN-116609. It covers only
`nutanix-cloud-native/cluster-api-runtime-extensions-nutanix`. Parent outcomes
that need other repositories are not acceptance criteria of this build.

## Problem

NKP needs new clusters to be ClusterClass-based and patched by CAREN. Existing
non-ClusterClass clusters stay as they are. CAREN has no vSphere support: the
generic handler sets no CAPV field and installs no cloud provider, so Machines
never become Running.

## Required behaviour

### API and variables

- **R1.** Variables handler `VSphereClusterConfigVars` (`vsphereclusterconfigvars-dv`)
  returns `clusterConfig` with `Required: true` and a schema from `VSphereClusterConfig`.
- **R2.** Variables handler `VSphereWorkerConfigVars` (`vsphereworkerconfigvars-dv`)
  returns `workerConfig` with `Required: true` and a schema from `VSphereWorkerNodeConfig`,
  in which `vsphere.machineDetails` is required.
- **R3.** `clusterConfig.vsphere` is required.
  - `controlPlaneEndpoint` (required), the existing `ControlPlaneEndpointSpec`, including `virtualIP`.
  - `server` (required). MaxLength 253. XValidation accepts an IPv4 address
    (`isIP(self) && ip(self).family() == 4`) or a lowercase DNS name that is not an IP,
    not made only of digits and dots, and matches
    `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`.
    Message: `server must be a lowercase DNS name or an IPv4 address, without scheme, port or path`.
  - `thumbprint` (optional). Pattern `^([0-9A-Fa-f]{2}:)+[0-9A-Fa-f]{2}$`, at most 95 characters.
  - `credentials.secretRef.name` (required). Immutable after creation
    (`self == oldSelf`, message `credentials cannot be changed after cluster creation`).
- **R4.** `VSphereClusterConfigSpec` inlines `KubeadmClusterConfigSpec`, `GenericClusterConfigSpec`,
  `kubeProxy`, `extraAPIServerCertSANs`, and `addons` of type `VSphereAddons`.
  `controlPlane` (`VSphereControlPlaneSpec`) is required and its `vsphere.machineDetails` is required.
  No vSphere field is added to `api/variables/`.
- **R5.** `VSphereAddons` rejects `cni.provider` other than `Cilium`
  (`only the Cilium CNI provider is supported on vSphere`) and `ccm.credentials`
  (`the vSphere CPI uses clusterConfig.vsphere.credentials; addons.ccm.credentials must not be set`).
- **R6.** `VSphereMachineDetails` required fields: `template`, `datacenter`, `networks` (1–8 `{name}`),
  `numCPUs` (at least 2), `memoryMiB` (at least 1024), `diskGiB` (at least 1).
  `datacenter` matches `^[^,\s\v\x{85}\p{Z}]([^,]*[^,\s\v\x{85}\p{Z}])?$`.
  Optional: `folder`, `resourcePool`, `datastore`, `storagePolicyName`.
  `diskGiB` must also be at least the template disk size; admission cannot check that (R13).

### Topology mutation

- **R7.** `vsphereClusterv7configpatch` patches `VSphereClusterTemplate`: `server`, `thumbprint`
  (unset when empty), `identityRef` `{kind: Secret, name}`, `controlPlaneEndpoint` `{host, port}`.
- **R8.** The same handler applies generic kube-vip handling for
  `clusterConfig.vsphere.controlPlaneEndpoint`. With `virtualIP`, it adds the kube-vip manifest
  and, for Kubernetes 1.29+, the `configure-for-kube-vip.sh` commands. Without `virtualIP`,
  it removes the file.
- **R9.** Control-plane `VSphereMachineTemplate` is patched from `controlPlane.vsphere.machineDetails`:
  `template`, `datacenter`, `numCPUs`, `memoryMiB`, `diskGiB`, and `network.devices` in order
  (`networkName`, `dhcp4: true`). Optional fields are set only when present. `server` and
  `thumbprint` stay unset.
- **R10.** The cluster handler runs `genericmutation.MetaMutators` and `ControlPlaneMetaMutators`.
- **R11.** `vsphereWorkerv7configpatch` patches each MachineDeployment template from
  `workerConfig.vsphere.machineDetails` and runs `WorkerMetaMutators`. The worker
  `datacenter`, including a MachineDeployment override, must equal
  `clusterConfig.controlPlane.vsphere.machineDetails.datacenter`. A mismatch fails the
  patch and names both values. The CPI searches only the control-plane datacenter, so a
  worker in another datacenter would boot without a providerID.
- **R12.** Mutators treat an absent `clusterConfig.vsphere`, `controlPlane.vsphere`, or
  `workerConfig.vsphere` as a no-op. Admission rejects those omissions for classes that use
  CAREN's vSphere schemas.
- **R13.** Changing `machineDetails` rolls Machines. A `diskGiB` below the template disk size
  passes admission and fails on the new VM with CAPV's `can't resize template disk down`.
  Docs must say this.

### Opt-in and credentials claim

- **R14.** Lifecycle behaviour applies only when the ClusterClass named by
  `spec.topology.classRef` has a `discoverVariablesExtension` starting with
  `vsphereclusterconfigvars-dv.`. The CPI hook also requires
  `infrastructure.cluster.x-k8s.io` / `VSphereCluster` and `clusterConfig.addons.ccm`.
  `addons.ccm.strategy` is ignored. The shared `ClusterConfigSpec` decode is unchanged.
- **R14a.** `BeforeClusterCreate` claims the credentials Secret:
  1. Missing Secret fails, naming it.
  2. An owner of kind `VSphereCluster` in `infrastructure.cluster.x-k8s.io` whose object is not
     labelled `cluster.x-k8s.io/cluster-name=<this cluster>` fails with
     `Secret <name> is already used by VSphereCluster <owner>`.
  3. Annotation `caren.nutanix.com/vsphere-credentials-claimed-by` of `<cluster-name>/<uid>` for a
     different Cluster that still exists with that UID fails with
     `Secret <name> is claimed by Cluster <cluster-name>`. A stale claim is replaced.
  4. Otherwise the hook writes `<this cluster name>/<uid>` with `retry.RetryOnConflict`.
  The hook never reads or logs `username` or `password`.

### Cloud provider

- **R15.** The CPI hook on `AfterControlPlaneInitialized` and `BeforeClusterUpgrade` fails when
  the Secret is missing or `username` / `password` is absent or empty. The message names the key
  and contains no value. Nothing is written to the workload cluster in that case.
- **R16.** The hook server-side applies Secret `kube-system/vsphere-cloud-secret`
  (`server_0`, `username_0`, `password_0`) and then, under `retry.RetryOnConflict`,
  removes any other key. Server-side apply alone leaves keys owned by another field
  manager, and CPI v1.36.0 rejects those. It also server-side applies ConfigMap
  `kube-system/cloud-config`
  key `vsphere.conf`, YAML-marshalled with the CPI field names:
  `global.port: 443`, `secretName`, `secretNamespace`, `thumbprint` or else `insecureFlag: true`,
  and `vcenter[<server>]` with `server` and `datacenters: [<control-plane datacenter>]`. No `labels`.
  No owner reference is added to the source Secret.
- **R17.** HelmChartProxy release `vsphere-cpi` in `kube-system`, chart `vsphere-cpi` 1.36.0 from
  `https://kubernetes.github.io/cloud-provider-vsphere`. Values: `config.enabled: false` and
  `daemonset.tag` from `--ccm.vsphere.cpi-versions`, defaulting to
  1.33 `v1.33.1`, 1.34 `v1.34.0`, 1.35 `v1.35.1`, 1.36 `v1.36.0`, 1.37 `v1.37.0`.
  A missing minor fails and names it. Values never contain credentials.
- **R18.** The hook is idempotent. `BeforeClusterUpgrade` submits the target minor's tag and
  does not wait. AWS and Nutanix CCM behaviour is unchanged.

### ClusterClass and chart

- **R19.** The chart renders `vsphere-quick-start` only when `deployDefaultClusterClasses` is true
  and `infrastructure.cluster.x-k8s.io/v1beta2/VSphereClusterTemplate` exists.
- **R20.** The class references the four extensions, uses `cloneMode: fullClone`, contains no
  `${...}` placeholder and no CAPV `users`, and carries the Nutanix CIS and STIG patches.
- **R21.** `helm-config.yaml` has `vsphere-cpi` 1.36.0. `make list-images` lists the CPI image
  for every tag in R17.
- **R22.** Existing handler output, default ClusterClasses, and `api/variables/` are unchanged.

## Acceptance criteria

- **AC-1.** `vsphereclusterconfigvars` validates `server`, required fields, and `credentials` (R3–R5).
  Test: `pkg/handlers/vsphere/clusterconfig/variables_test.go`.
- **AC-2.** `vsphereworkerconfigvars` is required and validates machine details, including datacenter.
  Test: `pkg/handlers/vsphere/workerconfig/variables_test.go` and the clusterconfig variable test.
- **AC-3.** Calico is rejected; Cilium is accepted. Same clusterconfig variable test.
- **AC-4.** Cluster template fields of R7, and no patch when `clusterConfig.vsphere` is unset.
  Test: `pkg/handlers/vsphere/mutation/vspherecluster/inject_test.go`.
- **AC-5.** kube-vip file added when `virtualIP` is set and removed when it is not.
  Test: `pkg/handlers/vsphere/mutation/controlplanevirtualip/inject_test.go`.
- **AC-6.** Control-plane machine mapping.
  Test: `pkg/handlers/vsphere/mutation/machinedetails/inject_control_plane_test.go`.
- **AC-7.** Worker mapping, and no patch when `workerConfig` is unset.
  Test: `pkg/handlers/vsphere/mutation/machinedetails/inject_worker_test.go`.
- **AC-8.** CPI content builders.
  Test: `pkg/handlers/lifecycle/ccm/vsphere/handler_test.go`.
- **AC-9.** CCM dispatcher calls vSphere only when R14 holds, and leaves AWS and Nutanix dispatch unchanged.
  Test: `pkg/handlers/lifecycle/ccm/handler_test.go`.
- **AC-10.** Generated artefacts stay in sync and `vsphere-cluster-class.yaml` has the R20 content.
- **AC-11.** The chart renders `vsphere-quick-start` only with the CAPV API.
- **AC-12.** Kind smoke test without vCenter. Manual.
- **AC-13.** vCenter end-to-end run. Manual.
- **AC-14.** No existing handler output, default ClusterClass, or shared variable aggregate changes.
- **AC-15.** Docs listed in the plan exist and pass lint.
- **AC-16.** CPI hook integration against a fake remote cluster.
  Test: `pkg/handlers/lifecycle/ccm/vsphere/handler_integration_test.go`.
- **AC-17.** `make api.sync.capv` and `cd api && go build ./...`.
- **AC-18.** Addon harnesses cover vSphere, including `ccm/vsphere/values-template.yaml`.
- **AC-19.** Credentials claim.
  Test: `pkg/handlers/lifecycle/vspherecredentials/handler_test.go`.

## Exclusions

Pre-provisioned infrastructure, NKP CLI changes, vSphere CSI, Calico on vSphere, a separate CPI
account, IPv6 vCenter addresses, static IPs, supervisor mode, CRS for the CPI, waiting for CPI
readiness during upgrade, propagating rotated credentials outside the two CPI hooks, migrating
existing clusters, and a CI vSphere e2e test.

## Compatibility

New handlers start at v7. There is no v6 copy. Upgrading CAREN does not change existing handler
output. vSphere hooks run only for classes that reference `vsphereclusterconfigvars-dv.`.
