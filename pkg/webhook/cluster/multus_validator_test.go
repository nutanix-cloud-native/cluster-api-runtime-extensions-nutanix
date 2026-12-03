// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"encoding/json"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	caaphv1 "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/external/sigs.k8s.io/cluster-api-addon-provider-helm/api/v1alpha1"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	apivariables "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/variables"
)

var _ = Describe("MultusValidator", func() {
	var (
		scheme  *runtime.Scheme
		decoder admission.Decoder
	)

	BeforeEach(func() {
		scheme = runtime.NewScheme()
		Expect(corev1.AddToScheme(scheme)).To(Succeed())
		Expect(clusterv1.AddToScheme(scheme)).To(Succeed())
		Expect(caaphv1.AddToScheme(scheme)).To(Succeed())
		Expect(v1alpha1.AddToScheme(scheme)).To(Succeed())
		decoder = admission.NewDecoder(scheme)
	})

	newClusterWithMultus := func(multus *v1alpha1.Multus) *clusterv1.Cluster {
		c := createTestCluster(
			"test-cluster",
			"test-namespace",
			v1alpha1.KubeProxyModeIPTables,
			&v1alpha1.CNI{
				Provider: v1alpha1.CNIProviderCilium,
				GenericCNI: v1alpha1.GenericCNI{
					Multus: multus,
				},
			},
		)
		c.Annotations = map[string]string{
			v1alpha1.ClusterUUIDAnnotationKey: "uuid-1234",
		}
		return c
	}

	makeUpdateRequest := func(oldCluster, newCluster *clusterv1.Cluster) admission.Request {
		oldRaw, err := json.Marshal(oldCluster)
		Expect(err).NotTo(HaveOccurred())
		newRaw, err := json.Marshal(newCluster)
		Expect(err).NotTo(HaveOccurred())
		return admission.Request{
			AdmissionRequest: admissionv1.AdmissionRequest{
				Operation: admissionv1.Update,
				OldObject: runtime.RawExtension{Raw: oldRaw},
				Object:    runtime.RawExtension{Raw: newRaw},
				RequestKind: &metav1.GroupVersionKind{
					Group:   clusterv1.GroupVersion.Group,
					Version: clusterv1.GroupVersion.Version,
					Kind:    "Cluster",
				},
			},
		}
	}

	It("allows Create and Delete operations", func() {
		cluster := newClusterWithMultus(nil)
		cl := fake.NewClientBuilder().WithScheme(scheme).Build()
		v := NewMultusValidator(cl, decoder)

		createReq := createAdmissionRequest(cluster)
		Expect(v.Validator()(context.Background(), createReq).Allowed).To(BeTrue())

		deleteReq := createAdmissionRequest(cluster)
		deleteReq.Operation = admissionv1.Delete
		Expect(v.Validator()(context.Background(), deleteReq).Allowed).To(BeTrue())
	})

	It("denies removing addons.cni.multus while an active multus HelmChartProxy exists", func() {
		oldCluster := newClusterWithMultus(&v1alpha1.Multus{})
		newCluster := newClusterWithMultus(nil)
		hcp := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "multus-uuid-1234",
				Namespace: "test-namespace",
			},
		}
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(hcp).Build()
		v := NewMultusValidator(cl, decoder)

		resp := v.Validator()(context.Background(), makeUpdateRequest(oldCluster, newCluster))
		Expect(resp.Allowed).To(BeFalse())
		Expect(resp.Result.Message).To(ContainSubstring("multus-uuid-1234"))
		Expect(resp.Result.Message).To(ContainSubstring("delete the HelmChartProxy first"))
	})

	It("allows removing addons.cni.multus once multus HelmChartProxy is absent or deleting", func() {
		oldCluster := newClusterWithMultus(&v1alpha1.Multus{})
		newCluster := newClusterWithMultus(nil)

		clAbsent := fake.NewClientBuilder().WithScheme(scheme).Build()
		vAbsent := NewMultusValidator(clAbsent, decoder)
		Expect(
			vAbsent.Validator()(context.Background(), makeUpdateRequest(oldCluster, newCluster)).Allowed,
		).To(BeTrue())

		now := metav1.Now()
		deletingHCP := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "multus-uuid-1234",
				Namespace:         "test-namespace",
				DeletionTimestamp: &now,
				Finalizers:        []string{"helmchartproxy.addons.cluster.x-k8s.io"},
			},
		}
		clDeleting := fake.NewClientBuilder().WithScheme(scheme).WithObjects(deletingHCP).Build()
		vDeleting := NewMultusValidator(clDeleting, decoder)
		Expect(
			vDeleting.Validator()(context.Background(), makeUpdateRequest(oldCluster, newCluster)).Allowed,
		).To(BeTrue())
	})

	It("allows updates on brownfield clusters where multus remained nil despite an active HelmChartProxy", func() {
		oldCluster := newClusterWithMultus(nil)
		newCluster := newClusterWithMultus(nil)
		newCluster.Spec.Topology.Version = "v1.36.0"
		hcp := &caaphv1.HelmChartProxy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "multus-uuid-1234",
				Namespace: "test-namespace",
			},
		}
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(hcp).Build()
		v := NewMultusValidator(cl, decoder)

		Expect(v.Validator()(context.Background(), makeUpdateRequest(oldCluster, newCluster)).Allowed).To(BeTrue())
	})

	It("allows fixing malformed oldCluster variables without blocking", func() {
		oldCluster := newClusterWithMultus(nil)
		oldCluster.Spec.Topology.Variables[0].Value.Raw = []byte(`{"addons":{"cni":"broken"}}`)
		newCluster := newClusterWithMultus(nil)
		cl := fake.NewClientBuilder().WithScheme(scheme).Build()
		v := NewMultusValidator(cl, decoder)

		Expect(v.Validator()(context.Background(), makeUpdateRequest(oldCluster, newCluster)).Allowed).To(BeTrue())
	})
})

func TestMultusValidatorEnvtest(t *testing.T) {
	g := NewWithT(t)

	withMultusVar, err := apivariables.MarshalToClusterVariable(
		v1alpha1.ClusterConfigVariableName,
		&apivariables.ClusterConfigSpec{
			Addons: &apivariables.Addons{
				CNI: &v1alpha1.CNI{
					Provider: v1alpha1.CNIProviderCilium,
					GenericCNI: v1alpha1.GenericCNI{
						Multus: &v1alpha1.Multus{},
					},
				},
			},
		},
	)
	g.Expect(err).NotTo(HaveOccurred())

	withoutMultusVar, err := apivariables.MarshalToClusterVariable(
		v1alpha1.ClusterConfigVariableName,
		&apivariables.ClusterConfigSpec{
			Addons: &apivariables.Addons{
				CNI: &v1alpha1.CNI{
					Provider: v1alpha1.CNIProviderCilium,
				},
			},
		},
	)
	g.Expect(err).NotTo(HaveOccurred())

	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: "test-multus-guard-",
			Namespace:    metav1.NamespaceDefault,
			Labels: map[string]string{
				clusterv1.ProviderNameLabel: "nutanix",
			},
		},
		Spec: clusterv1.ClusterSpec{
			Topology: clusterv1.Topology{
				ClassRef:  clusterv1.ClusterClassRef{Name: "dummy-class"},
				Version:   "v1.35.0",
				Variables: []clusterv1.ClusterVariable{*withMultusVar},
			},
		},
	}
	g.Expect(env.Client.Create(ctx, cluster)).To(Succeed())
	t.Cleanup(func() {
		_ = env.Client.Delete(ctx, cluster)
	})

	clusterUUID := cluster.Annotations[v1alpha1.ClusterUUIDAnnotationKey]
	g.Expect(clusterUUID).NotTo(BeEmpty())

	hcp := &caaphv1.HelmChartProxy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "multus-" + clusterUUID,
			Namespace: metav1.NamespaceDefault,
		},
		Spec: caaphv1.HelmChartProxySpec{
			ChartName:        "multus",
			RepoURL:          "https://nutanix.github.io/helm-releases",
			ReleaseNamespace: metav1.NamespaceSystem,
			ReleaseName:      "multus",
			ClusterSelector:  metav1.LabelSelector{},
		},
	}
	g.Expect(env.Client.Create(ctx, hcp)).To(Succeed())
	t.Cleanup(func() {
		_ = env.Client.Delete(ctx, hcp)
	})

	// Removing addons.cni.multus while HelmChartProxy exists must be denied by /validate-cluster.
	cluster.Spec.Topology.Variables = []clusterv1.ClusterVariable{*withoutMultusVar}
	err = env.Client.Update(ctx, cluster)
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("multus-" + clusterUUID))

	// Deleting the HelmChartProxy unblocks removing addons.cni.multus.
	g.Expect(env.Client.Delete(ctx, hcp)).To(Succeed())
	g.Expect(env.Client.Get(ctx, ctrlclient.ObjectKeyFromObject(cluster), cluster)).To(Succeed())
	cluster.Spec.Topology.Variables = []clusterv1.ClusterVariable{*withoutMultusVar}
	g.Expect(env.Client.Update(ctx, cluster)).To(Succeed())
}
