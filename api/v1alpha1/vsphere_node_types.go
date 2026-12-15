// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

// VSphereNetwork is one VM network device. CAREN connects it with DHCP4.
type VSphereNetwork struct {
	// Name is the vSphere network name.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Name string `json:"name"`
}

// VSphereMachineDetails is the VM placement and size copied onto a VSphereMachineTemplate.
// diskGiB must also be at least the source template's disk size. Admission cannot check that;
// a smaller value is rejected later by CAPV with "can't resize template disk down".
type VSphereMachineDetails struct {
	// Template is the VM template to clone.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Template string `json:"template"`

	// Datacenter is passed unchanged to CAPV and the CPI. The CPI joins its datacenter list with
	// commas and splits on commas, then TrimSpace, so a comma or surrounding whitespace would name
	// a different datacenter.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:Pattern=`^[^,\s\v\x{85}\p{Z}]([^,]*[^,\s\v\x{85}\p{Z}])?$`
	Datacenter string `json:"datacenter"`

	// Networks are attached in order, each with DHCP4.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	Networks []VSphereNetwork `json:"networks"`

	// NumCPUs is the number of virtual processors. CAPV's minimum is 2.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Minimum=2
	NumCPUs int32 `json:"numCPUs"`

	// MemoryMiB is the VM memory in MiB.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Minimum=1024
	MemoryMiB int64 `json:"memoryMiB"`

	// DiskGiB is the VM disk size in GiB.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Minimum=1
	DiskGiB int32 `json:"diskGiB"`

	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Folder string `json:"folder,omitempty"`

	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	ResourcePool string `json:"resourcePool,omitempty"`

	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Datastore string `json:"datastore,omitempty"`

	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	StoragePolicyName string `json:"storagePolicyName,omitempty"`
}

// VSphereControlPlaneNodeSpec is the control-plane VM configuration.
type VSphereControlPlaneNodeSpec struct {
	// +kubebuilder:validation:Required
	MachineDetails VSphereMachineDetails `json:"machineDetails"`
}

// VSphereWorkerNodeSpec is the worker VM configuration.
type VSphereWorkerNodeSpec struct {
	// +kubebuilder:validation:Required
	MachineDetails VSphereMachineDetails `json:"machineDetails"`
}
