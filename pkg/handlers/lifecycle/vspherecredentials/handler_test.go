// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vspherecredentials

import (
	"context"
	"errors"
	"fmt"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/test/helpers"
)

func TestVSphereCredentials(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "vSphere credentials claim suite")
}

var _ = Describe("BeforeClusterCreate credentials claim", func() {
	var (
		ctx    = context.Background()
		scheme = runtime.NewScheme()
		c      ctrlclient.Client
	)

	BeforeEach(func() {
		utilruntime.Must(clientgoscheme.AddToScheme(scheme))
		utilruntime.Must(clusterv1.AddToScheme(scheme))
		utilruntime.Must(apiextensionsv1.AddToScheme(scheme))
		var err error
		c, err = helpers.TestEnv.GetK8sClientWithScheme(scheme)
		Expect(err).NotTo(HaveOccurred())
		ensureVSphereClusterCRD(ctx, c)
	})

	It("claims the Secret and accepts the same Cluster again", func() {
		class := createClass(ctx, c, true)
		cluster, secret := createClusterAndSecret(ctx, c, class.Name, "creds")
		handler := New(c, c)

		Expect(run(ctx, handler, cluster)).To(Succeed())
		Expect(claimOf(ctx, c, secret)).To(Equal(cluster.Name + "/" + string(cluster.UID)))

		Expect(run(ctx, handler, cluster)).To(Succeed())
		Expect(claimOf(ctx, c, secret)).To(Equal(cluster.Name + "/" + string(cluster.UID)))
	})

	It("rejects a second Cluster and names the claimant", func() {
		class := createClass(ctx, c, true)
		owner, secret := createClusterAndSecret(ctx, c, class.Name, "shared")
		Expect(run(ctx, New(c, c), owner)).To(Succeed())

		other := createCluster(ctx, c, class.Name, secret.Name)
		err := run(ctx, New(c, c), other)
		Expect(err).To(MatchError(ContainSubstring("Secret " + secret.Name + " is claimed by Cluster " + owner.Name)))
	})

	It("replaces a claim whose Cluster no longer exists", func() {
		class := createClass(ctx, c, true)
		gone, secret := createClusterAndSecret(ctx, c, class.Name, "stale")
		Expect(run(ctx, New(c, c), gone)).To(Succeed())
		Expect(c.Delete(ctx, gone)).To(Succeed())

		next := createCluster(ctx, c, class.Name, secret.Name)
		Expect(run(ctx, New(c, c), next)).To(Succeed())
		Expect(claimOf(ctx, c, secret)).To(Equal(next.Name + "/" + string(next.UID)))
	})

	It("replaces a claim whose Cluster was recreated with a new UID", func() {
		class := createClass(ctx, c, true)
		first, secret := createClusterAndSecret(ctx, c, class.Name, "recreated")
		Expect(run(ctx, New(c, c), first)).To(Succeed())
		oldUID := first.UID
		Expect(c.Delete(ctx, first)).To(Succeed())

		recreated := first.DeepCopy()
		recreated.ResourceVersion = ""
		recreated.UID = ""
		Expect(c.Create(ctx, recreated)).To(Succeed())
		Expect(recreated.UID).NotTo(Equal(oldUID))

		Expect(run(ctx, New(c, c), recreated)).To(Succeed())
		Expect(claimOf(ctx, c, secret)).To(Equal(recreated.Name + "/" + string(recreated.UID)))
	})

	It("rejects a Secret owned by an unrelated VSphereCluster", func() {
		class := createClass(ctx, c, true)
		cluster, secret := createClusterAndSecret(ctx, c, class.Name, "owned-other")
		createVSphereCluster(ctx, c, "other-vsphere", cluster.Namespace, "")
		secret.OwnerReferences = []metav1.OwnerReference{{
			APIVersion: "infrastructure.cluster.x-k8s.io/v1beta2",
			Kind:       "VSphereCluster",
			Name:       "other-vsphere",
			UID:        types.UID("other"),
		}}
		Expect(c.Update(ctx, secret)).To(Succeed())

		err := run(ctx, New(c, c), cluster)
		Expect(
			err,
		).To(MatchError(ContainSubstring("Secret " + secret.Name + " is already used by VSphereCluster other-vsphere")))
	})

	It("accepts a Secret owned by this Cluster's VSphereCluster", func() {
		class := createClass(ctx, c, true)
		cluster, secret := createClusterAndSecret(ctx, c, class.Name, "owned-self")
		createVSphereCluster(ctx, c, "self-vsphere", cluster.Namespace, cluster.Name)
		secret.OwnerReferences = []metav1.OwnerReference{{
			APIVersion: "infrastructure.cluster.x-k8s.io/v1beta2",
			Kind:       "VSphereCluster",
			Name:       "self-vsphere",
			UID:        types.UID("self"),
		}}
		Expect(c.Update(ctx, secret)).To(Succeed())

		Expect(run(ctx, New(c, c), cluster)).To(Succeed())
		Expect(claimOf(ctx, c, secret)).To(ContainSubstring(cluster.Name + "/"))
	})

	It("fails when the Secret is missing", func() {
		class := createClass(ctx, c, true)
		cluster := createCluster(ctx, c, class.Name, "missing-secret")
		err := run(ctx, New(c, c), cluster)
		Expect(err).To(MatchError(ContainSubstring("Secret missing-secret not found")))
	})

	It("retries a conflict and rejects a competing live claim", func() {
		class := createClass(ctx, c, true)
		cluster, secret := createClusterAndSecret(ctx, c, class.Name, "conflict")
		rival := createCluster(ctx, c, class.Name, secret.Name)
		wrapper := &conflictClient{Client: c, conflicts: 1, rival: rival}
		err := run(ctx, New(wrapper, c), cluster)
		Expect(err).To(MatchError(ContainSubstring(
			"Secret " + secret.Name + " is claimed by Cluster " + rival.Name,
		)))
		Expect(claimOf(ctx, c, secret)).To(Equal(rival.Name + "/" + string(rival.UID)))
		Expect(wrapper.conflicts).To(Equal(0))
	})

	It("does nothing when the class does not reference the extension", func() {
		class := createClass(ctx, c, false)
		cluster, secret := createClusterAndSecret(ctx, c, class.Name, "noop")
		Expect(run(ctx, New(c, c), cluster)).To(Succeed())
		Expect(claimOf(ctx, c, secret)).To(BeEmpty())
	})
})

func run(ctx context.Context, handler *Handler, cluster *clusterv1.Cluster) error {
	resp := &runtimehooksv1.BeforeClusterCreateResponse{}
	handler.BeforeClusterCreate(ctx, &runtimehooksv1.BeforeClusterCreateRequest{Cluster: *cluster}, resp)
	if resp.GetStatus() == runtimehooksv1.ResponseStatusFailure {
		return errors.New(resp.GetMessage())
	}
	return nil
}

func claimOf(ctx context.Context, c ctrlclient.Client, secret *corev1.Secret) string {
	current := &corev1.Secret{}
	Expect(c.Get(ctx, ctrlclient.ObjectKeyFromObject(secret), current)).To(Succeed())
	return current.Annotations[ClaimedByAnnotation]
}

func createClass(ctx context.Context, c ctrlclient.Client, optIn bool) *clusterv1.ClusterClass {
	discover := "someone-else-dv.example.com"
	if optIn {
		discover = "vsphereclusterconfigvars-dv.cluster-api-runtime-extensions-nutanix"
	}
	class := &clusterv1.ClusterClass{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "vsphere-class-", Namespace: corev1.NamespaceDefault},
		Spec: clusterv1.ClusterClassSpec{
			Infrastructure: clusterv1.InfrastructureClass{
				TemplateRef: clusterv1.ClusterClassTemplateReference{
					APIVersion: "infrastructure.cluster.x-k8s.io/v1beta2",
					Kind:       "VSphereClusterTemplate",
					Name:       "infra",
				},
			},
			ControlPlane: clusterv1.ControlPlaneClass{
				TemplateRef: clusterv1.ClusterClassTemplateReference{
					APIVersion: "controlplane.cluster.x-k8s.io/v1beta2",
					Kind:       "KubeadmControlPlaneTemplate",
					Name:       "cp",
				},
			},
			Patches: []clusterv1.ClusterClassPatch{{
				Name: "cluster-config",
				External: &clusterv1.ExternalPatchDefinition{
					DiscoverVariablesExtension: discover,
					GeneratePatchesExtension:   "vsphereclusterv7configpatch-gp.cluster-api-runtime-extensions-nutanix",
				},
			}},
		},
	}
	Expect(c.Create(ctx, class)).To(Succeed())
	return class
}

func createCluster(ctx context.Context, c ctrlclient.Client, className, secretName string) *clusterv1.Cluster {
	cluster := &clusterv1.Cluster{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "vsphere-", Namespace: corev1.NamespaceDefault},
		Spec: clusterv1.ClusterSpec{
			InfrastructureRef: clusterv1.ContractVersionedObjectReference{
				APIGroup: "infrastructure.cluster.x-k8s.io",
				Kind:     "VSphereCluster",
				Name:     "infra",
			},
			Topology: clusterv1.Topology{
				ClassRef: clusterv1.ClusterClassRef{Name: className},
				Version:  "v1.35.3",
				Variables: []clusterv1.ClusterVariable{{
					Name: "clusterConfig",
					Value: apiextensionsv1.JSON{Raw: []byte(fmt.Sprintf(
						`{"vsphere":{"server":"vcenter.example.com","controlPlaneEndpoint":{"host":"192.0.2.10","port":6443},"credentials":{"secretRef":{"name":%q}}}}`,
						secretName,
					))},
				}},
			},
		},
	}
	Expect(c.Create(ctx, cluster)).To(Succeed())
	return cluster
}

func createClusterAndSecret(
	ctx context.Context,
	c ctrlclient.Client,
	className, secretSuffix string,
) (*clusterv1.Cluster, *corev1.Secret) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{GenerateName: secretSuffix + "-", Namespace: corev1.NamespaceDefault},
		Data:       map[string][]byte{"username": []byte("u"), "password": []byte("p")},
	}
	Expect(c.Create(ctx, secret)).To(Succeed())
	return createCluster(ctx, c, className, secret.Name), secret
}

func createVSphereCluster(ctx context.Context, c ctrlclient.Client, name, namespace, clusterName string) {
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("infrastructure.cluster.x-k8s.io/v1beta2")
	obj.SetKind("VSphereCluster")
	obj.SetName(name)
	obj.SetNamespace(namespace)
	if clusterName != "" {
		obj.SetLabels(map[string]string{"cluster.x-k8s.io/cluster-name": clusterName})
	}
	Expect(c.Create(ctx, obj)).To(Succeed())
}

func ensureVSphereClusterCRD(ctx context.Context, c ctrlclient.Client) {
	crd := &apiextensionsv1.CustomResourceDefinition{}
	key := ctrlclient.ObjectKey{Name: "vsphereclusters.infrastructure.cluster.x-k8s.io"}
	err := c.Get(ctx, key, crd)
	if apierrors.IsNotFound(err) {
		crd = &apiextensionsv1.CustomResourceDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name},
			Spec: apiextensionsv1.CustomResourceDefinitionSpec{
				Group: "infrastructure.cluster.x-k8s.io",
				Names: apiextensionsv1.CustomResourceDefinitionNames{
					Kind:     "VSphereCluster",
					ListKind: "VSphereClusterList",
					Plural:   "vsphereclusters",
					Singular: "vspherecluster",
				},
				Scope: apiextensionsv1.NamespaceScoped,
				Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
					Name:    "v1beta2",
					Served:  true,
					Storage: true,
					Schema: &apiextensionsv1.CustomResourceValidation{
						OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
							Type:                   "object",
							XPreserveUnknownFields: new(true),
						},
					},
				}},
			},
		}
		Expect(c.Create(ctx, crd)).To(Succeed())
	} else {
		Expect(err).NotTo(HaveOccurred())
	}
	Eventually(func() bool {
		current := &apiextensionsv1.CustomResourceDefinition{}
		if err := c.Get(ctx, key, current); err != nil {
			return false
		}
		for _, cond := range current.Status.Conditions {
			if cond.Type == apiextensionsv1.Established && cond.Status == apiextensionsv1.ConditionTrue {
				return true
			}
		}
		return false
	}).Should(BeTrue())
}

type conflictClient struct {
	ctrlclient.Client
	conflicts int
	rival     *clusterv1.Cluster
}

func (c *conflictClient) Update(ctx context.Context, obj ctrlclient.Object, opts ...ctrlclient.UpdateOption) error {
	if c.conflicts > 0 {
		c.conflicts--
		current := &corev1.Secret{}
		if err := c.Client.Get(ctx, ctrlclient.ObjectKeyFromObject(obj), current); err != nil {
			return err
		}
		if current.Annotations == nil {
			current.Annotations = map[string]string{}
		}
		current.Annotations[ClaimedByAnnotation] = c.rival.Name + "/" + string(c.rival.UID)
		if err := c.Client.Update(ctx, current); err != nil {
			return err
		}
		return apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, obj.GetName(), errors.New("injected"))
	}
	return c.Client.Update(ctx, obj, opts...)
}
