package service

import (
	"testing"
)

func TestDockerServiceOnDemand(t *testing.T) {
	svc := newDockerService()
	if svc == nil {
		t.Fatal("expected non-nil service")
	}

	// On demand availability check
	avail := svc.IsAvailable()
	t.Logf("Docker is available: %v", avail)
	if !avail {
		t.Skip("Docker is not currently running, skipping container list test")
	}

	containers, err := svc.ListContainers(false)
	if err != nil {
		t.Fatalf("ListContainers error: %v", err)
	}
	t.Logf("Found %d running containers", len(containers))
	for _, c := range containers {
		t.Logf(" - Container: %s (Image: %s, State: %s)", c.Name, c.Image, c.State)
	}

	// Check that CheckAvailableNow works
	if !svc.CheckAvailableNow() {
		t.Fatal("expected CheckAvailableNow to return true")
	}

	// Check that ResetCheckCooldown works
	svc.ResetCheckCooldown()
	if !svc.IsAvailable() {
		t.Fatal("expected IsAvailable to return true after reset")
	}
}
