+++
title = "vSphere credentials claim"
+++

Before the topology controller creates the VSphereCluster, CAREN claims the identity Secret named by
`clusterConfig.vsphere.credentials.secretRef.name`.

The claim is the annotation `caren.nutanix.com/vsphere-credentials-claimed-by` with value `<cluster-name>/<uid>`.

- A missing Secret fails the hook. Cluster API retries.
- A Secret owned by a VSphereCluster that is not labelled `cluster.x-k8s.io/cluster-name` for this Cluster is rejected.
- A claim held by another Cluster that still exists with the same UID is rejected.
- A claim whose Cluster is gone, or whose UID no longer matches, is replaced.
- The update uses optimistic concurrency and is retried on conflict.

The hook does not read `username` or `password`. A Cluster that loses the claim never gets a VSphereCluster, so CAPV's
delete path does not run for it. Deleting the Cluster that owns the Secret removes that Secret through CAPV.
