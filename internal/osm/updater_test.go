package osm

import (
	"testing"
	"time"
)

func TestCalculateBackoffBounds(t *testing.T) {
	if got := CalculateBackoff(0, 0); got != 15*time.Minute {
		t.Fatalf("expected default 15m for non-positive base, got %v", got)
	}
	if got := CalculateBackoff(1, 10); got != 10*time.Minute {
		t.Fatalf("expected 10m for 1 failure, got %v", got)
	}
	if got := CalculateBackoff(1000, 15); got != 120*time.Minute {
		t.Fatalf("expected capped 120m for huge failure count, got %v", got)
	}
}

func TestShouldRunTimezoneNormalization(t *testing.T) {
	warsaw := time.FixedZone("CET", 3600)
	// Last success at 23:30 UTC on Jan 10 == 00:30 CET on Jan 11 (same local day as 03:15 CET on Jan 11)
	lastUTC := time.Date(2026, 1, 10, 23, 30, 0, 0, time.UTC)
	nowCET := time.Date(2026, 1, 11, 3, 15, 0, 0, warsaw)

	st := UpdateStatus{
		AutoUpdateEnabled:    true,
		PreferredHour:        3,
		RetryIntervalMin:     15,
		LastSuccessfulUpdate: &lastUTC,
		LastStatus:           "SUCCESS",
	}
	should, reason := ShouldRun(nowCET, st)
	if should {
		t.Fatalf("expected ShouldRun=false when already succeeded on same local date, got true (%s)", reason)
	}
}
