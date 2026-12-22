package osm

import "testing"

func TestIsRestrictedRoadAccess(t *testing.T) {
	cases := []struct {
		name string
		tags map[string]string
		want bool
	}{
		{"public residential", map[string]string{"highway": "residential"}, false},
		{"private access", map[string]string{"highway": "residential", "access": "private"}, true},
		{"access no", map[string]string{"highway": "unclassified", "access": "no"}, true},
		{"motor_vehicle yes overrides access no", map[string]string{"highway": "residential", "access": "no", "motor_vehicle": "yes"}, false},
		{"motor_vehicle private", map[string]string{"highway": "residential", "motor_vehicle": "private"}, true},
		{"service driveway", map[string]string{"highway": "service", "service": "driveway"}, true},
		{"service parking_aisle", map[string]string{"highway": "service", "service": "parking_aisle"}, true},
		{"destination allowed", map[string]string{"highway": "living_street", "access": "destination"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsRestrictedRoadAccess(tc.tags); got != tc.want {
				t.Fatalf("IsRestrictedRoadAccess(%v) = %v, want %v", tc.tags, got, tc.want)
			}
		})
	}
}

func TestIsEnclosureBlockingHighway(t *testing.T) {
	if !IsEnclosureBlockingHighway("residential", false) {
		t.Fatal("public residential must block enclosure")
	}
	if IsEnclosureBlockingHighway("residential", true) {
		t.Fatal("restricted residential must not block enclosure")
	}
	if IsEnclosureBlockingHighway("service", false) {
		t.Fatal("highway=service must not block enclosure")
	}
	if IsEnclosureBlockingHighway("footway", false) {
		t.Fatal("footway must not block enclosure")
	}
}
