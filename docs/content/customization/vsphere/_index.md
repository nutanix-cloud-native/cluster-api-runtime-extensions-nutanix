+++
title = "vSphere"
weight = 5
+++

vSphere clusters use `clusterConfig.vsphere` for the vCenter connection and `controlPlane.vsphere.machineDetails`
for the control-plane virtual machines. Workers use a required cluster-level `workerConfig`.

A Cluster opts in by using a ClusterClass whose `discoverVariablesExtension` starts with
`vsphereclusterconfigvars-dv.`. The default class is `vsphere-quick-start`.

Required inputs:

- `clusterConfig.vsphere.server`
- `clusterConfig.vsphere.controlPlaneEndpoint`
- `clusterConfig.vsphere.credentials.secretRef.name`
- `clusterConfig.controlPlane.vsphere.machineDetails`
- `workerConfig.vsphere.machineDetails`

See [vCenter]({{< ref "vcenter" >}}), [control plane endpoint]({{< ref "control-plane-endpoint" >}}), and
[machine details]({{< ref "machine-details" >}}).
