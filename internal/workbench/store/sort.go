package store

import "sort"

func sortTargets(targets []Target) {
	sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
}
