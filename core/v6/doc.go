// Package v6 defines the Red Harness v6 search-platform domain.
//
// The package is deliberately independent of the v4/v5 Run model. It contains
// pure domain values, lifecycle validation, sealed payloads and the per-project
// event chain. Storage, transport, clocks and process I/O belong to adapters.
package v6
