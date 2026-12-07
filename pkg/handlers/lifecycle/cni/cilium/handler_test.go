// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package cilium

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/nutanix-cloud-native/cluster-api-runtime-extensions-nutanix/common/pkg/server"
)

func TestDefaultWaitTimeoutFitsWithinLifecycleHookTimeout(t *testing.T) {
	t.Parallel()

	assert.Less(
		t,
		defaultWaitTimeout,
		server.DefaultLifecycleHookHandlerTimeout,
		"defaultWaitTimeout must finish before the server-side lifecycle hook handler deadline expires",
	)
	assert.Equal(t, 20*time.Second, defaultWaitTimeout)
}
