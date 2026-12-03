+++
title = "CNI"
icon = "fa-solid fa-network-wired"
+++

When deploying a cluster with CAPI, deployment and configuration of CNI is up to the user. By leveraging CAPI cluster
lifecycle hooks, this handler deploys a requested CNI provider on the new cluster at the `AfterControlPlaneInitialized`
phase.

The hook uses either the [Cluster API Add-on Provider for Helm] or `ClusterResourceSet` to deploy the CNI resources
depending on the selected deployment strategy.

Currently the hook supports [Cilium](#cilium), [Calico](#calico), and [Flow](#flow) (Nutanix only) CNI providers, as
well as an optional [Multus](#multus) meta-CNI addon alongside the primary CNI.

## Cilium

Deployment of Cilium is opt-in via the  [provider-specific cluster configuration]({{< ref ".." >}}).

### Cilium Example

To enable deployment of Cilium on a cluster, specify the following values:

```yaml
apiVersion: cluster.x-k8s.io/v1beta1
kind: Cluster
metadata:
  name: <NAME>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Cilium
              strategy: HelmAddon
```

## Cilium Example With Custom Values

To enable deployment of Cilium on a cluster with custom helm values, specify the following:

```yaml
apiVersion: cluster.x-k8s.io/v1beta1
kind: Cluster
metadata:
  name: <NAME>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Cilium
              strategy: HelmAddon
              values:
                sourceRef:
                  name: <NAME> #name of ConfigMap present in same namespace
                  kind: <ConfigMap>
```

NOTE: Only ConfigMap kind objects will be allowed to refer helm values from.

ConfigMap Format:

```yaml
apiVersion: v1
data:
  values.yaml: |-
    cni:
      chainingMode: portmap
      exclusive: false
    ipam:
      mode: kubernetes
kind: ConfigMap
metadata:
  name: <CLUSTER_NAME>-cilium-cni-helm-values-template
  namespace: <CLUSTER_NAMESPACE>
```

NOTE: ConfigMap should contain complete helm values for Cilium as same will be applied to Cilium helm chart as it is.

### Default Cilium Specification

Please check the [default Cilium configuration].

### Cilium Load Balancer Mode

When kube-proxy is disabled, Cilium replaces it, and forwards traffic for LoadBalancer and NodePort Services using SNAT
mode. Direct Server Return (DSR) mode is not the default, because it is incompatible with some underlay networks. To
use DSR for a specific Service, add the following annotation to the Service:

```yaml
apiVersion: v1
kind: Service
metadata:
  annotations:
    service.cilium.io/forwarding-mode: dsr
```

Earlier versions used DSR mode for all Services. Existing clusters change to SNAT mode when their Kubernetes version is
upgraded. If the cluster has NodePort or LoadBalancer Services that are enrolled in Flow Network Security, the
`NutanixFlowNetworkSecurityDSRToSNAT` preflight check blocks the upgrade until every one of these Services has the
annotation.

## Select Deployment Strategy

To deploy the addon via `ClusterResourceSet` replace the value of `strategy` with `ClusterResourceSet`.

## Calico

Deployment of Calico is opt-in via the  [provider-specific cluster configuration]({{< ref ".." >}}).

### Calico Example

To enable deployment of Calico on a cluster, specify the following values:

```yaml
apiVersion: cluster.x-k8s.io/v1beta1
kind: Cluster
metadata:
  name: <NAME>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Calico
              strategy: HelmAddon
```

### ClusterResourceSet strategy

To deploy the addon via `ClusterResourceSet` replace the value of `strategy` with `ClusterResourceSet`.

When using the `ClusterResourceSet` strategy, the hook creates two `ClusterResourceSets`: one to deploy the Tigera
Operator, and one to deploy Calico via the Tigera `Installation` CRD. The Tigera Operator CRS is shared between all
clusters in the operator, whereas the Calico installation CRS is unique per cluster.

As ClusterResourceSets must exist in the same name as the cluster they apply to, the lifecycle hook copies default
ConfigMaps from the same namespace as the CAPI runtime extensions hook pod is running in. This enables users to
configure defaults specific for their environment rather than compiling the defaults into the binary.

The Helm chart comes with default configurations for the Calico Installation CRS per supported provider, but overriding
is possible. For example. to change Docker provider's Calico configuration, specify following helm argument when
deploying cluster-api-runtime-extensions-nutanix chart:

```shell
--set-file hooks.cni.calico.crsStrategy.defaultInstallationConfigMaps.DockerCluster.configMap.content=<file>
```

## Flow

Flow CNI is available for Nutanix clusters only. It uses the `HelmAddon` strategy exclusively
(`ClusterResourceSet` is not supported).

Flow CNI and OVN-Kubernetes need more node CPU and memory than Cilium or Calico. The Nutanix
Flow quick-start example uses 4 vCPU / 8Gi machines.

On a Nutanix VPC the guest NIC (`breth0`) is typically 1442 bytes. OVN-Kubernetes
then fails to start when the overlay MTU is larger than that interface, for example
`MTU (1442) of network interface breth0 is too small for specified overlay MTU (1458)`.
The default Flow values set `defaultMTU` and `nutanix-core-flow-ovn-kubernetes.mtu`
to `1350`, which fits that NIC. Clusters that need a different MTU can replace the
values with a ConfigMap, as shown below.

Flow CNI images are hosted on a private Docker Hub registry (`docker.io/nutanix`). If your
environment does not use a mirror or registry credentials configured via `imageRegistries`, you
must provide an image pull secret so the workload cluster can pull the Flow CNI images.

### Flow Example

To enable deployment of Flow CNI on a Nutanix cluster:

```yaml
apiVersion: cluster.x-k8s.io/v1beta1
kind: Cluster
metadata:
  name: <NAME>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Flow
```

### Flow Example With Image Pull Credentials

Create a `kubernetes.io/dockerconfigjson` Secret in the same namespace as the Cluster on the
management cluster:

```yaml
# You can create the Secret manifest manually:
apiVersion: v1
kind: Secret
metadata:
  name: nutanix-docker-hub-credentials
  namespace: <CLUSTER_NAMESPACE>
type: kubernetes.io/dockerconfigjson
data:
  .dockerconfigjson: <BASE64_ENCODED_DOCKER_CONFIG>
```

Or create it directly with kubectl using your Docker Hub credentials:

```shell
kubectl create secret docker-registry nutanix-docker-hub-credentials \
  --docker-username=<USERNAME> \
  --docker-password=<PASSWORD> \
  --namespace=<CLUSTER_NAMESPACE>
```

Then reference it in the cluster configuration:

```yaml
apiVersion: cluster.x-k8s.io/v1beta1
kind: Cluster
metadata:
  name: <NAME>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Flow
              imagePullCredentials:
                secretRef:
                  name: nutanix-docker-hub-credentials
```

The handler copies the Secret to the `flow-cni-system`, `flow-cns-system`, and
`ovn-kubernetes` namespaces on the workload cluster and configures the Flow CNI
Helm chart to use it for pulling images.

### Flow Example With Custom Values

To provide custom Helm values for Flow CNI, create a ConfigMap and reference it:

```yaml
apiVersion: cluster.x-k8s.io/v1beta1
kind: Cluster
metadata:
  name: <NAME>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Flow
              imagePullCredentials:
                secretRef:
                  name: nutanix-docker-hub-credentials
              values:
                sourceRef:
                  name: <NAME> #name of ConfigMap present in same namespace
                  kind: ConfigMap
```

### Default Flow Specification

Please check the [default Flow CNI configuration].

## Multus

Multus is an optional meta-CNI addon deployed via `HelmAddon` alongside the primary CNI (`Cilium`, `Calico`, or
`Flow`) when workloads need secondary network interfaces (`NetworkAttachmentDefinition`).

On new clusters across all supported providers (AWS, Docker, EKS, and Nutanix), Multus is **not** deployed unless
`clusterConfig.addons.cni.multus` is explicitly configured.

### Enabling Multus

To deploy Multus with CAREN's default configuration, set `addons.cni.multus: {}`:

```yaml
apiVersion: cluster.x-k8s.io/v1beta2
kind: Cluster
metadata:
  name: <NAME>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Cilium
              strategy: HelmAddon
              multus: {}
```

CAREN automatically configures `daemonConfig.readinessIndicatorFile` with the readiness socket path of the selected
primary CNI (`/run/cilium/cilium.sock`, `/var/run/calico/cni-server.sock`, or
`/var/run/ovn-kubernetes/cni/ovn-cni-server.sock`) so Multus waits for the primary CNI before reporting ready.

### Multus With Custom Helm Values

To customize the Multus Helm release (for example, restricting the `DaemonSet` with `nodeSelector` or lowering
`daemonConfig.logLevel`), create a `ConfigMap` in the same namespace as the `Cluster` and reference it via
`addons.cni.multus.values.sourceRef`:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: <CLUSTER_NAME>-multus-helm-values
  namespace: <CLUSTER_NAMESPACE>
data:
  values.yaml: |-
    nodeSelector:
      network.nutanix.com/secondary-interfaces: "true"
    daemonConfig:
      logLevel: error
---
apiVersion: cluster.x-k8s.io/v1beta2
kind: Cluster
metadata:
  name: <NAME>
  namespace: <CLUSTER_NAMESPACE>
spec:
  topology:
    variables:
      - name: clusterConfig
        value:
          addons:
            cni:
              provider: Cilium
              strategy: HelmAddon
              multus:
                values:
                  sourceRef:
                    kind: ConfigMap
                    name: <CLUSTER_NAME>-multus-helm-values
```

When `values.sourceRef` is used, CAREN preserves two operational defaults unless you explicitly set them in
`values.yaml`:

- `daemonConfig.readinessIndicatorFile` defaults to the primary CNI's socket path (also available in Go templates as
  `{{ .ReadinessSocketPath }}`). Set `readinessIndicatorFile: ""` to disable primary-CNI socket waiting.
- `resources.limits.memory` defaults to `null` (unbounded) so partial overrides do not inherit the upstream chart's
  `256Mi` memory limit during high-concurrency pod startups. Specify an explicit value such as `memory: 512Mi` if a
  hard memory limit is required.

Please check the [default Multus configuration] for the baseline values template.

### Cilium Compatibility (`cni.exclusive: false`)

Upstream Cilium defaults `cni.exclusive` to `true`, which renames other files in `/etc/cni/net.d/` and overwrites
Multus's CNI configuration. CAREN's built-in Cilium defaults already set `cni.exclusive: false`. If you supply custom
Cilium Helm values via `addons.cni.values.sourceRef` on a cluster where Multus is active, your Cilium `values.yaml`
**must** include `cni.exclusive: false`; CAREN validates this at both cluster admission and addon reconciliation time.

### Brownfield Nutanix and EKS Clusters

Earlier CAREN versions implicitly deployed a `multus-<cluster-uuid>` `HelmChartProxy` on Nutanix and EKS clusters
whenever `addons.cni` was configured. Upgrading CAREN preserves those brownfield deployments without modifying
`Cluster.spec`: as long as an active `multus-<cluster-uuid>` `HelmChartProxy` exists in the cluster's namespace, CAREN
continues reconciling it with default values during cluster upgrades. Setting `addons.cni.multus` on a brownfield
cluster adopts the existing `HelmChartProxy` in place.

### Removing Multus From an Existing Cluster

Removing `addons.cni.multus` from `Cluster.spec` is blocked by admission validation while the `multus-<cluster-uuid>`
`HelmChartProxy` still exists so Multus cannot be silently left orphaned on cluster nodes. To uninstall Multus:

1. Delete the `HelmChartProxy` in the management cluster namespace so CAAPH uninstalls the Helm release:

   ```shell
   kubectl delete helmchartproxy -n <CLUSTER_NAMESPACE> multus-<CLUSTER_UUID>
   ```

2. Remove `addons.cni.multus` from the `Cluster` specification (skip this step on brownfield clusters where
   `addons.cni.multus` was never set).
3. Roll the cluster's control-plane and worker nodes so any residual `/etc/cni/net.d/00-multus.conf` configuration on
   existing node filesystems is replaced cleanly by the primary CNI.

[Cluster API Add-on Provider for Helm]: https://github.com/kubernetes-sigs/cluster-api-addon-provider-helm

{{< mdl-disable "<!-- markdownlint-disable MD013 MD034 -->" >}}

[default Cilium configuration]: https://github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/blob/v{{< param "version" >}}/charts/cluster-api-runtime-extensions-nutanix/addons/cni/cilium/values-template.yaml
[default Flow CNI configuration]: https://github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/blob/v{{< param "version" >}}/charts/cluster-api-runtime-extensions-nutanix/addons/cni/nutanix-flow/values-template.yaml
[default Multus configuration]: https://github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/blob/v{{< param "version" >}}/charts/cluster-api-runtime-extensions-nutanix/addons/cni/multus/values-template.yaml

{{< mdl-disable "<!-- markdownlint-restore -->" >}}
