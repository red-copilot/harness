// Package dispatch implements the v6 scheduling loop over the transport-neutral
// protocol client. It claims open Intents with server-issued leases, renders
// pack prompts, supervises workers, renews leases, submits proposals and records
// stagnation. It never writes the graph directly.
package dispatch
