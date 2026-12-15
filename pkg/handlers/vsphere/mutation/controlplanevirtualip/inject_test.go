// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package controlplanevirtualip

import (
	"context"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	bootstrapv1 "sigs.k8s.io/cluster-api/api/bootstrap/kubeadm/v1beta2"
	clusterv1beta2 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest/request"
	genericvip "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/generic/mutation/kubeadm/controlplanevirtualip"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/test/helpers"
)

func TestControlPlaneVirtualIPPatch(t *testing.T) {
	gomega.RegisterFailHandler(Fail)
	RunSpecs(t, "vSphere ControlPlane virtual IP suite")
}

var _ = Describe("Generate vSphere ControlPlane virtual IP patches", func() {
	requestItemBuilder := request.KubeadmControlPlaneTemplateRequestItemBuilder{}
	requestItem := requestItemBuilder.WithFiles(bootstrapv1.File{
		Path:    "/etc/kubernetes/manifests/kube-vip.yaml",
		Content: kubeVIPTemplate,
	}).NewRequest("")

	endpoint := func(virtualIP bool) v1alpha1.ControlPlaneEndpointSpec {
		spec := v1alpha1.ControlPlaneEndpointSpec{Host: "192.0.2.10", Port: 6443}
		if virtualIP {
			spec.VirtualIPSpec = &v1alpha1.ControlPlaneVirtualIPSpec{
				Provider: v1alpha1.VirtualIPProviderKubeVIP,
			}
		}
		return spec
	}

	testDefs := []capitest.PatchTestDef{
		{
			Name: "kube-vip file is rendered when virtualIP is set",
			Vars: []runtimehooksv1.Variable{
				capitest.VariableWithValue(
					v1alpha1.ClusterConfigVariableName,
					endpoint(true),
					v1alpha1.VSphereVariableName,
					genericvip.VariableName,
				),
			},
			RequestItem: requestItem,
			ExpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{
					Operation: "replace",
					Path:      "/spec/template/spec/kubeadmConfigSpec/files/0/content",
					ValueMatcher: gomega.SatisfyAll(
						gomega.ContainSubstring("192.0.2.10"),
						gomega.ContainSubstring("6443"),
					),
				},
				{
					Operation: "add",
					Path:      "/spec/template/spec/kubeadmConfigSpec/preKubeadmCommands",
					ValueMatcher: gomega.ContainElement(
						gomega.ContainSubstring("configure-for-kube-vip.sh"),
					),
				},
				{
					Operation: "add",
					Path:      "/spec/template/spec/kubeadmConfigSpec/postKubeadmCommands",
					ValueMatcher: gomega.ContainElement(
						gomega.ContainSubstring("configure-for-kube-vip.sh"),
					),
				},
			},
		},
		{
			Name: "kube-vip file is removed when virtualIP is unset",
			Vars: []runtimehooksv1.Variable{
				capitest.VariableWithValue(
					v1alpha1.ClusterConfigVariableName,
					endpoint(false),
					v1alpha1.VSphereVariableName,
					genericvip.VariableName,
				),
			},
			RequestItem: requestItem,
			ExpectedPatchMatchers: []capitest.JSONPatchMatcher{
				{
					Operation:    "remove",
					Path:         "/spec/template/spec/kubeadmConfigSpec/files",
					ValueMatcher: gomega.BeNil(),
				},
			},
		},
	}

	for _, tt := range testDefs {
		It(tt.Name, func() {
			clientScheme := runtime.NewScheme()
			utilruntime.Must(clientgoscheme.AddToScheme(clientScheme))
			utilruntime.Must(clusterv1beta2.AddToScheme(clientScheme))
			client, err := helpers.TestEnv.GetK8sClientWithScheme(clientScheme)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			cluster := &clusterv1beta2.Cluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:      request.ClusterName,
					Namespace: request.Namespace,
				},
				Spec: clusterv1beta2.ClusterSpec{
					Topology: clusterv1beta2.Topology{
						ClassRef: clusterv1beta2.ClusterClassRef{Name: "dummy-class"},
						Version:  "v1.35.3",
					},
				},
			}
			gomega.Expect(client.Create(context.Background(), cluster)).To(gomega.Succeed())
			DeferCleanup(func() {
				gomega.Expect(client.Delete(context.Background(), cluster)).To(gomega.Succeed())
			})

			patchGenerator := func() mutation.GeneratePatches {
				return mutation.NewMetaGeneratePatchesHandler("", client, NewPatch()).(mutation.GeneratePatches)
			}
			capitest.AssertGeneratePatches(GinkgoT(), patchGenerator, &tt)
		})
	}
})

const kubeVIPTemplate = `
apiVersion: v1
kind: Pod
metadata:
  name: kube-vip
spec:
  containers:
    - name: kube-vip
      env:
        - name: address
          value: "{{ .Address }}"
        - name: port
          value: "{{ .Port }}"
`
