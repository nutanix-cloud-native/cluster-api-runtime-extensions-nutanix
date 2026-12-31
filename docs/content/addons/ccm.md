+++
title = "Cloud controller manager"
icon = "fa-solid fa-cloud"
+++

CAREN installs a cloud controller manager for clusters whose ClusterClass opts in.

## vSphere CPI

The vSphere CPI runs only when all of the following are true:

- `spec.infrastructureRef` is `infrastructure.cluster.x-k8s.io` / `VSphereCluster`
- the ClusterClass has a `discoverVariablesExtension` that starts with `vsphereclusterconfigvars-dv.`
- `clusterConfig.addons.ccm` is set

`addons.ccm.strategy` is ignored. `addons.ccm.credentials` is rejected. The CPI uses
`clusterConfig.vsphere.credentials`, the same Secret CAPV uses. Those credentials are copied to
`kube-system/vsphere-cloud-secret` on the workload cluster and are not placed in Helm values.

The chart is `vsphere-cpi` 1.36.0 from `https://kubernetes.github.io/cloud-provider-vsphere`, release name
`vsphere-cpi` in `kube-system`. `config.enabled` is false, so the chart mounts ConfigMap `kube-system/cloud-config`
and does not create its own Secret. The image tag comes from `--ccm.vsphere.cpi-versions` for the Cluster's
Kubernetes minor.

On `BeforeClusterUpgrade` CAREN submits the HelmChartProxy for the target minor and does not wait. The new CPI can
start before, during, or after the node upgrade, the same as the AWS cloud controller manager.

A custom ClusterClass gets this behaviour only when it references `vsphereclusterconfigvars-dv.`. A class that
declares its own `vsphere` variable is left alone.
