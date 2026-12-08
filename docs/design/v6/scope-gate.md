# R2a: Authorization Envelope and Claim-Time Scope Gate

## Threat model

Workers and planners are untrusted. They may choose an action, but they must not
be able to turn a malformed or stale authorization declaration into executable
work. The scope gate protects the Project trust boundary from accidental scope
drift and from replaying work after an authorization window has ended. It does
not defend against an operator who can rewrite the SQLite file or the host
network.

## Declaration vs. ACL

A `ScopeManifest` is an auditable declaration bound into the `project.created`
event. It records the authorization reference, optional customer/engagement
identity, allowed CIDRs/domains/ports, exclusions and validity window. It is
**not** a network ACL. Address and domain checks bind the declared target to the
declared envelope; callers remain responsible for container isolation, routing,
egress controls and any other network enforcement.

CIDR matching uses `net/netip`. Domains are matched case-insensitively: an exact
entry matches only that host, while `*.example.com` matches subdomains but not
the apex. Exclusions are evaluated before allow rules and deny overrides allow.
Port `0` in the scope port list means any port; an address without a port is
treated as an unbound host declaration.

## Enforcement points

- `projects.create` validates the optional envelope, requires a non-empty
  `authorization_ref`, and requires every concrete `Target.Addresses` entry to
  be inside the envelope. Invalid input fails with `invalid_argument` and a
  stable scope reason.
- `intents.claim` re-evaluates the persisted scope in the same SQLite
  transaction before issuing a lease. A not-yet-valid or expired window fails
  with `forbidden` and `scope_window_not_started` or `scope_window_expired`; a
  target binding failure fails with `scope_target_denied`. Rejected claims do
  not mutate the Intent, issue a lease or append an event.
- Replay and online projection loading validate the scope and its target binding.
  A scope-less legacy Project remains valid and its canonical encoding is
  unchanged.

## Non-goals

- No network ACL, firewall rule, container network policy or egress proxy is
  implemented in this slice.
- No DNS resolution, redirect following or IP pinning is performed. A domain
  declaration is a host-name authorization declaration, not proof of the address
  a worker will contact.
- No tenant/role model beyond the existing v6 protocol roles is introduced.

Container isolation and egress enforcement remain explicit follow-up work.
