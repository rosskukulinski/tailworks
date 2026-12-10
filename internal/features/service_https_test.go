package features

import (
	"slices"
	"testing"
)

// TestServiceHTTPSOffered (#749): hosts offer service-https. mgmt adds it
// to a placement's needs itself (mgmt/servicehttps.go), since only mgmt
// knows whether the workload has a Service.
func TestServiceHTTPSOffered(t *testing.T) {
	if !slices.Contains(Host(), ServiceHTTPS) {
		t.Fatal("hosts must advertise service-https")
	}
}
