// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vspherecredentials

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
	commonhandlers "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/lifecycle"
	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/variables"
	vspherehandlers "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/pkg/handlers/vsphere"
)

const (
	// ClaimedByAnnotation records "<cluster-name>/<uid>" of the Cluster that owns the credentials Secret.
	ClaimedByAnnotation = "caren.nutanix.com/vsphere-credentials-claimed-by"

	vsphereClusterGroup = "infrastructure.cluster.x-k8s.io"
	vsphereClusterKind  = "VSphereCluster"
	clusterNameLabel    = "cluster.x-k8s.io/cluster-name"
)

var (
	_ commonhandlers.Named          = &Handler{}
	_ lifecycle.BeforeClusterCreate = &Handler{}
)

func New(c client.Client, reader client.Reader) *Handler {
	return &Handler{client: c, reader: reader}
}

type Handler struct {
	client client.Client
	// reader is the uncached API reader. Secret, ClusterClass, and claimant
	// lookups must not use the informer cache: it can show the updated Secret
	// before it shows the Cluster that just claimed it.
	reader client.Reader
}

func (h *Handler) Name() string {
	return "VSphereCredentialsClaim"
}

func (h *Handler) BeforeClusterCreate(
	ctx context.Context,
	req *runtimehooksv1.BeforeClusterCreateRequest,
	resp *runtimehooksv1.BeforeClusterCreateResponse,
) {
	if err := h.claim(ctx, &req.Cluster); err != nil {
		resp.SetStatus(runtimehooksv1.ResponseStatusFailure)
		resp.SetMessage(err.Error())
	}
}

func (h *Handler) claim(ctx context.Context, cluster *clusterv1.Cluster) error {
	uses, err := vspherehandlers.UsesCARENVSphereVariables(ctx, h.reader, cluster)
	if err != nil {
		return fmt.Errorf("failed to read ClusterClass for vSphere opt-in: %w", err)
	}
	if !uses {
		return nil
	}

	varMap := variables.ClusterVariablesToVariablesMap(cluster.Spec.Topology.Variables)
	vsphereSpec, err := variables.Get[v1alpha1.VSphereSpec](
		varMap,
		v1alpha1.ClusterConfigVariableName,
		v1alpha1.VSphereVariableName,
	)
	if err != nil {
		if variables.IsNotFoundError(err) {
			return nil
		}
		return fmt.Errorf("failed to read clusterConfig.vsphere: %w", err)
	}

	secretName := vsphereSpec.Credentials.SecretRef.Name
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		return h.claimOnce(ctx, cluster, secretName)
	})
}

func (h *Handler) claimOnce(ctx context.Context, cluster *clusterv1.Cluster, secretName string) error {
	secret := &corev1.Secret{}
	secretKey := client.ObjectKey{Namespace: cluster.Namespace, Name: secretName}
	if err := h.reader.Get(ctx, secretKey, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("Secret %s not found", secretName)
		}
		return err
	}

	if err := h.rejectForeignOwner(ctx, cluster, secret); err != nil {
		return err
	}
	if err := h.rejectLiveClaim(ctx, cluster, secret); err != nil {
		return err
	}

	want := cluster.Name + "/" + string(cluster.UID)
	if secret.Annotations[ClaimedByAnnotation] == want {
		return nil
	}
	if secret.Annotations == nil {
		secret.Annotations = map[string]string{}
	}
	secret.Annotations[ClaimedByAnnotation] = want
	return h.client.Update(ctx, secret)
}

func (h *Handler) rejectForeignOwner(
	ctx context.Context,
	cluster *clusterv1.Cluster,
	secret *corev1.Secret,
) error {
	for _, owner := range secret.OwnerReferences {
		gv, err := schema.ParseGroupVersion(owner.APIVersion)
		if err != nil || gv.Group != vsphereClusterGroup || owner.Kind != vsphereClusterKind {
			continue
		}
		obj := &unstructured.Unstructured{}
		obj.SetAPIVersion(owner.APIVersion)
		obj.SetKind(owner.Kind)
		getErr := h.reader.Get(ctx, types.NamespacedName{Namespace: secret.Namespace, Name: owner.Name}, obj)
		labelled := getErr == nil && obj.GetLabels()[clusterNameLabel] == cluster.Name
		if !labelled {
			return fmt.Errorf("Secret %s is already used by VSphereCluster %s", secret.Name, owner.Name)
		}
	}
	return nil
}

func (h *Handler) rejectLiveClaim(ctx context.Context, cluster *clusterv1.Cluster, secret *corev1.Secret) error {
	claim := secret.Annotations[ClaimedByAnnotation]
	name, uid, ok := strings.Cut(claim, "/")
	if !ok || name == "" || uid == "" {
		return nil
	}
	if name == cluster.Name && types.UID(uid) == cluster.UID {
		return nil
	}

	other := &clusterv1.Cluster{}
	err := h.reader.Get(ctx, types.NamespacedName{Namespace: cluster.Namespace, Name: name}, other)
	if err == nil && string(other.UID) == uid {
		return fmt.Errorf("Secret %s is claimed by Cluster %s", secret.Name, name)
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	// The named Cluster is gone, or it was recreated with a different UID. The claim is stale.
	ctrl.LoggerFrom(ctx).V(5).Info("replacing stale vSphere credentials claim", "secret", secret.Name)
	return nil
}
