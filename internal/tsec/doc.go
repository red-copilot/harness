// Package tsec integrates the TSecBench Challenges API with Red Harness v6.
//
// The package owns the benchmark control-plane credential, request pacing,
// challenge instance accounting, target reachability and flag extraction. It
// never gives the benchmark token to workers or includes it in results.
package tsec
