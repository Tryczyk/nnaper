package osm

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"nnaper/internal/testdb"
)

func TestParseTurnRestriction(t *testing.T) {
	members := []RelationMember{{ID: 1, Type: 1, Role: "from"}, {ID: 9, Type: 0, Role: "via"}, {ID: 2, Type: 1, Role: "to"}}
	banned := []turnRestriction{{fromWay: 1, viaNode: 9, toWay: 2}}
	for name, tc := range map[string]struct {
		tags    map[string]string
		members []RelationMember
		want    []turnRestriction
	}{
		"no turn":          {map[string]string{"restriction": "no_left_turn"}, members, banned},
		"only turn":        {map[string]string{"restriction": "only_straight_on"}, members, []turnRestriction{{1, 9, 2, true}}},
		"cars only":        {map[string]string{"restriction:motorcar": "no_right_turn"}, members, banned},
		"trucks only":      {map[string]string{"restriction:hgv": "no_right_turn"}, members, nil},
		"cars exempt":      {map[string]string{"restriction": "no_left_turn", "except": "bus; motorcar"}, members, nil},
		"buses exempt":     {map[string]string{"restriction": "no_left_turn", "except": "bus"}, members, banned},
		"time dependent":   {map[string]string{"restriction:conditional": "no_left_turn @ (07:00-09:00)"}, members, nil},
		"via way":          {map[string]string{"restriction": "no_u_turn"}, []RelationMember{members[0], {ID: 5, Type: 1, Role: "via"}, members[2]}, nil},
		"missing via":      {map[string]string{"restriction": "no_u_turn"}, []RelationMember{members[0], members[2]}, nil},
		"several from way": {map[string]string{"restriction": "no_entry"}, append([]RelationMember{{ID: 7, Type: 1, Role: "from"}}, members...), []turnRestriction{{7, 9, 2, false}, {1, 9, 2, false}}},
	} {
		tc.tags["type"] = "restriction"
		if got := parseTurnRestriction(RelationData{Tags: tc.tags, Members: tc.members}); !(len(got) == 0 && len(tc.want) == 0) && !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
	if got := parseTurnRestriction(RelationData{Tags: map[string]string{"type": "route", "restriction": "no_left_turn"}, Members: members}); got != nil {
		t.Errorf("non-restriction relation: %+v", got)
	}
}

func TestReplaceTurnRestrictions_DB(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, list := range [][]turnRestriction{
		{{1, 9, 2, false}, {1, 9, 2, false}, {1, 9, 3, true}},
		{{4, 8, 5, false}, {4, 8, 6, false}},
	} {
		if err := replaceTurnRestrictions(ctx, tx, list); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM osm_turn_restrictions`).Scan(&n); err != nil || n != 2 {
			t.Fatalf("rows=%d err=%v, want 2", n, err)
		}
	}
}

// TestTurnRestrictionsFromRealPBF runs only when OSM_TEST_PBF points at a real extract.
func TestTurnRestrictionsFromRealPBF(t *testing.T) {
	path := os.Getenv("OSM_TEST_PBF")
	if path == "" {
		t.Skip("OSM_TEST_PBF not set")
	}
	var all, used, only int
	if err := ReadPBF(filepath.Clean(path), Callbacks{OnRelation: func(r RelationData) {
		if r.Tags["type"] != "restriction" {
			return
		}
		all++
		if list := parseTurnRestriction(r); len(list) > 0 {
			used++
			if list[0].onlyTurn {
				only++
			}
		}
	}}); err != nil {
		t.Fatal(err)
	}
	t.Logf("relations=%d used=%d only=%d", all, used, only)
	if used == 0 {
		t.Fatal("no restrictions found")
	}
}
