// Package arena adapts one competition, benchmark or engagement to the
// harness without teaching the kernel anything about it.
//
// The package is deliberately thin: five verbs, a declarative config, and
// three mechanisms (http, file, static). A new platform is a YAML file; if it
// needs a new verb, the abstraction is wrong.
//
// Two rules keep it that way:
//
//   - Nothing here imports core or engine. Platform differences flow inwards
//     as data (task, target, budget), never as code.
//   - A wrong submission is not an error. Transport, auth, rate limiting and
//     malformed responses are *infrastructure* failures and are typed as such;
//     a rejected flag is a normal Credit with Accepted=false. Mixing the two
//     hides "the link is down" behind "we missed the flag".
package arena
