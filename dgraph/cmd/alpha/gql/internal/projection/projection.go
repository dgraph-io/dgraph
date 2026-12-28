//go:build gql_experiment

/*
 * SPDX-License-Identifier: Apache-2.0
 */

package projection

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
)

const (
	MaxSources = 1000
	maxRows    = 1000
)

// Table holds the requested column, including when there are no matches.
type Table struct {
	Columns []string    `json:"columns"`
	Rows    [][1]string `json:"rows"`
}

// FromDQL verifies each source and its destinations before returning one column.
// Neither absent fields nor duplicate roots can stand in for a missing pair.
func FromDQL(ctx context.Context, data []byte, column string, manifest map[string][]string) *Table {
	var result struct {
		Passengers []struct {
			UID    string
			Booked []struct{ UID string }
		}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if !json.Valid(data) || d.Decode(&result) != nil || result.Passengers == nil ||
		len(result.Passengers) != len(manifest) || len(result.Passengers) > MaxSources {
		return nil
	}
	table := &Table{Columns: []string{column}, Rows: make([][1]string, 0)}
	seen := make(map[string]bool)
	for _, p := range result.Passengers {
		want, ok := manifest[p.UID]
		if !ok || seen[p.UID] || len(p.Booked) != len(want) || ctx.Err() != nil {
			return nil
		}
		seen[p.UID] = true
		var targets []string
		for _, child := range p.Booked {
			targets = append(targets, child.UID)
		}
		slices.Sort(targets)
		if !slices.Equal(targets, want) || len(table.Rows)+len(targets) > maxRows {
			return nil
		}
		for _, id := range targets {
			table.Rows = append(table.Rows, [1]string{id})
		}
	}
	return table
}
