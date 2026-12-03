// Copyright 2024 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// Package multus provides a lifecycle handler for the optional Multus meta-CNI addon.
//
// On new clusters across all providers (AWS, Docker, EKS, and Nutanix), Multus is explicitly
// opt-in via clusterConfig.addons.cni.multus and supports custom Helm values via
// clusterConfig.addons.cni.multus.values.sourceRef while preserving primary-CNI readiness
// socket waiting and unbounded memory limits unless explicitly overridden.
//
// For brownfield Nutanix and EKS clusters where Multus was previously deployed implicitly,
// MultusHandler continues reconciling an existing active multus-<cluster-uuid> HelmChartProxy
// with default values without mutating Cluster.spec.
package multus
