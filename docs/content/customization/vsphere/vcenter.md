+++
title = "vCenter"
+++

`server` is the vCenter address. It must be a lowercase DNS name or an IPv4 address, with no scheme, port, or path.
`vcenter.example.com` and `192.0.2.10` are accepted. `https://vcenter.example.com`, `vcenter.example.com:443`, and
`fd01::1` are rejected.

`thumbprint` is optional. It is the colon-separated SHA-1 fingerprint of the vCenter certificate. When it is omitted,
CAPV and the vSphere CPI skip TLS verification (`insecureFlag: true` in `vsphere.conf`). Set a thumbprint in any
environment that is not a lab.

`credentials.secretRef.name` is the Secret in the Cluster namespace with keys `username` and `password`. The reference
cannot be changed after the Cluster is created. Rotate the username or password by editing the Secret. CAREN claims the
Secret for the Cluster before the VSphereCluster is created. See
[credentials claim]({{< ref "vsphere-credentials-claim" >}}).
