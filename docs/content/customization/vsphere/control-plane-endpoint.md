+++
title = "Control plane endpoint"
+++

`controlPlaneEndpoint` is the Kubernetes API address.

```yaml
controlPlaneEndpoint:
  host: 192.0.2.10
  port: 6443
  virtualIP:
    provider: KubeVIP
```

With `virtualIP` set, CAREN adds `/etc/kubernetes/manifests/kube-vip.yaml` and, on Kubernetes 1.29 and later, the
`configure-for-kube-vip.sh` kubeadm commands. Without `virtualIP`, CAREN removes the kube-vip manifest. An external
load balancer must then serve `host` and `port`.
