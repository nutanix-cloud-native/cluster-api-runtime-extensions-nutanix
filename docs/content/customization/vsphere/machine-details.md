+++
title = "Machine details"
+++

`machineDetails` is copied onto the `VSphereMachineTemplate`. Changing it rolls the Machines. Nothing is resized in
place.

Required fields:

- `template` and `datacenter`, 1 to 1024 characters
- `networks`, 1 to 8 entries of `{name}`
- `numCPUs`, at least 2
- `memoryMiB`, at least 1024
- `diskGiB`, at least 1

`datacenter` cannot contain a comma or leading or trailing whitespace, including Unicode spaces. The CPI joins
datacenters with commas and then splits and trims them, so those characters would select a different datacenter.
`my dc`, `dc: one #1`, and `0123` are accepted.

The vSphere CPI is configured with only the control-plane datacenter, and it searches only that list. A worker
`datacenter`, including a MachineDeployment variable override, must be the same value. CAREN rejects the patch
otherwise, before the VM is created. A worker in a different datacenter would boot without a providerID.

Optional fields are `folder`, `resourcePool`, `datastore`, and `storagePolicyName`.

`diskGiB` must also be at least the source VM template's disk size. Admission cannot check the template. A smaller
value still updates the MachineTemplate, and each new VM fails with CAPV's error `can't resize template disk down`.
With the default rollout strategy the existing Machines stay until `diskGiB` is large enough. A successful increase of
`numCPUs`, `memoryMiB`, or `diskGiB` rolls the Machines, and Node capacity then shows the new CPU, memory, and
ephemeral storage.
