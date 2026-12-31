// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package request

import (
	"context"
	"fmt"

	jsonpatch "github.com/evanphx/json-patch/v5"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	runtimehooksv1 "sigs.k8s.io/cluster-api/api/runtime/hooks/v1alpha1"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/capi/clustertopology/handlers/mutation"
	commonrequest "github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/testutils/capitest/request"
)

// ApplyGeneratePatches runs the handler and applies the JSON patch for item.
// The returned bytes are the object after the patch. An empty patch leaves the fixture unchanged.
func ApplyGeneratePatches(
	handler mutation.GeneratePatches,
	vars []runtimehooksv1.Variable,
	item runtimehooksv1.GeneratePatchesRequestItem,
) ([]byte, error) {
	req := &runtimehooksv1.GeneratePatchesRequest{
		Variables: vars,
		Items: []runtimehooksv1.GeneratePatchesRequestItem{
			item,
			{
				HolderReference: runtimehooksv1.HolderReference{
					APIVersion: clusterv1.GroupVersion.String(),
					Kind:       "Cluster",
					Namespace:  commonrequest.Namespace,
					Name:       commonrequest.ClusterName,
				},
			},
		},
	}
	resp := &runtimehooksv1.GeneratePatchesResponse{}
	handler.GeneratePatches(context.Background(), req, resp)
	if resp.Status == runtimehooksv1.ResponseStatusFailure {
		return nil, fmt.Errorf("generate patches failed: %s", resp.Message)
	}

	patched := item.Object.Raw
	for _, got := range resp.Items {
		if got.UID != item.UID || len(got.Patch) == 0 || string(got.Patch) == "[]" {
			continue
		}
		ops, err := jsonpatch.DecodePatch(got.Patch)
		if err != nil {
			return nil, fmt.Errorf("decode patch: %w", err)
		}
		patched, err = ops.Apply(patched)
		if err != nil {
			return nil, fmt.Errorf("apply patch: %w", err)
		}
	}
	return patched, nil
}
