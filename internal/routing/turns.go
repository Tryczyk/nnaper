package routing

import (
	"context"
	"log"
	"slices"
	"time"
)

// turnRule is an OSM turn restriction seen from its via node.
type turnRule struct {
	fromWay, toWay int64
	onlyTurn       bool
}

type turnFrom struct {
	edgeIdx int
	node    int64
}

type turnLimits struct {
	banned []int // edges that must not be taken
	only   []int // if set, the only edges that may be taken
}

// applyTurnRules resolves way-level rules to edges of this graph. Call after the last AddEdge.
// A rule whose way passes through the via node instead of ending there is ambiguous and is ignored.
func (g *Graph) applyTurnRules(rules map[int64][]turnRule) {
	g.turns = make(map[turnFrom]turnLimits)
	for node, list := range rules {
		if _, ok := g.NodeCoords[node]; !ok {
			continue
		}
		edgeOfWay := make(map[int64]int)
		ambiguous := make(map[int64]bool)
		for _, idx := range g.nodeEdges[node] {
			way := g.Edges[idx].WayID
			if _, dup := edgeOfWay[way]; dup {
				ambiguous[way] = true
			}
			edgeOfWay[way] = idx
		}
		for _, r := range list {
			from, okFrom := edgeOfWay[r.fromWay]
			to, okTo := edgeOfWay[r.toWay]
			if !okFrom || !okTo || ambiguous[r.fromWay] || ambiguous[r.toWay] {
				continue
			}
			key := turnFrom{edgeIdx: from, node: node}
			lim := g.turns[key]
			if r.onlyTurn {
				lim.only = append(lim.only, to)
			} else {
				lim.banned = append(lim.banned, to)
			}
			g.turns[key] = lim
		}
	}
}

// turnAllowed reports whether a car that reached node by fromEdge may continue on toEdge.
func (g *Graph) turnAllowed(fromEdge int, node int64, toEdge int) bool {
	lim, ok := g.turns[turnFrom{edgeIdx: fromEdge, node: node}]
	if !ok {
		return true
	}
	if len(lim.only) > 0 && !slices.Contains(lim.only, toEdge) {
		return false
	}
	return !slices.Contains(lim.banned, toEdge)
}

// getTurnRules returns all restrictions by via node. They are few compared to road edges
// (tens of thousands for Poland), so the whole table is cached.
func (s *Service) getTurnRules(ctx context.Context) map[int64][]turnRule {
	const key = "all"
	if s.pool == nil {
		return nil
	}
	if cached, ok := s.turnCache.Get(key); ok {
		return cached
	}
	loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := s.pool.Query(loadCtx, `SELECT via_node, from_way, to_way, only_turn FROM osm_turn_restrictions`)
	if err != nil {
		log.Printf("[ROUTING] Zakazy skrętu niedostępne, trasa bez nich: %v", err)
		return nil
	}
	defer rows.Close()
	rules := make(map[int64][]turnRule)
	for rows.Next() {
		var node int64
		var r turnRule
		if err := rows.Scan(&node, &r.fromWay, &r.toWay, &r.onlyTurn); err != nil {
			log.Printf("[ROUTING] Błąd odczytu zakazów skrętu: %v", err)
			return nil
		}
		rules[node] = append(rules[node], r)
	}
	if err := rows.Err(); err != nil {
		log.Printf("[ROUTING] Błąd odczytu zakazów skrętu: %v", err)
		return nil
	}
	s.turnCache.Set(key, rules)
	return rules
}
