// Package sqlite implements the Red Harness v6 single-writer SQLite store.
//
// The adapter owns the independent v4/v5-free schema, idempotent command log,
// append-only project journal, replayable projections, lease fencing,
// projection verification and internal claim recovery/reaping. Server and
// dispatch code depend on the platform/store interfaces, never these SQL
// details.
package sqlite
