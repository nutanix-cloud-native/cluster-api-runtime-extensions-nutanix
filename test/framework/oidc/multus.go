// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"bytes"
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/api/v1alpha1"
)

// EnableMultusInClusterTemplate injects clusterConfig.addons.cni.multus: {} into the Cluster
// document's topology variables while preserving multi-document YAML and quoted placeholders.
func EnableMultusInClusterTemplate(raw []byte) ([]byte, error) {
	docs, err := decodeYAMLDocuments(raw)
	if err != nil {
		return nil, err
	}

	patched := false
	for _, doc := range docs {
		root := clusterMappingRoot(doc)
		if root == nil {
			continue
		}
		vars := mappingValue(mappingValue(mappingValue(root, "spec"), "topology"), "variables")
		if vars == nil || vars.Kind != yaml.SequenceNode {
			return nil, errors.New("cluster template has no spec.topology.variables with addons.cni")
		}
		for _, item := range vars.Content {
			if item.Kind != yaml.MappingNode {
				continue
			}
			name := mappingValue(item, "name")
			if name == nil || name.Value != v1alpha1.ClusterConfigVariableName {
				continue
			}
			cniNode := mappingValue(mappingValue(mappingValue(item, "value"), "addons"), v1alpha1.CNIVariableName)
			if cniNode == nil || cniNode.Kind != yaml.MappingNode {
				return nil, errors.New("clusterConfig variable has no addons.cni mapping")
			}
			setMappingValue(cniNode, "multus", &yaml.Node{
				Kind:  yaml.MappingNode,
				Style: yaml.FlowStyle,
			})
			patched = true
			break
		}
	}
	if !patched {
		return nil, errors.New("cluster template contains no Cluster document with addons.cni")
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	for _, doc := range docs {
		if err := enc.Encode(doc); err != nil {
			return nil, fmt.Errorf("encoding patched cluster template: %w", err)
		}
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("closing YAML encoder: %w", err)
	}
	return buf.Bytes(), nil
}
