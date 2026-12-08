# Knowledge version-range matching

Status: implemented in `platform/domain/knowledge.go`.

## Scope

This change upgrades the executable-knowledge candidate filter from literal
version prefixes to optional bounded ranges. It does not change the graph,
worker protocol, command execution, or completion authority.

## Entry model

`KnowledgeEntry` keeps `version_prefix` for compatibility and adds:

- `version_min` (inclusive lower bound, optional)
- `version_max` (upper bound, optional)
- `version_max_exclusive` (makes the upper bound exclusive)

A range is present when either bound is set. An entry may not combine a range
with `version_prefix`; that ambiguity is rejected when the knowledge base is
constructed. An entry with no version fields remains a service-only match.

## Version grammar

The matcher intentionally uses a small banner-oriented grammar rather than
semver:

```text
version := [vV] core suffix? build?
core    := decimal ("." decimal)*
suffix  := ("-" | "_")? (alpha | beta | rc) decimal?
         | p decimal
         | letter+ decimal?
build   := ("+" | "~" | "-" | "_" | ".") opaque
```

Examples accepted by the parser include `2.4.49`, `2.4`, `2`, `v2.4.49`,
`1.2.3p1`, `8.2p1`, `1.0.2k`, `3.0.0-rc1`, and distro-style tails such as
`2.4.49-1ubuntu1`.

## Comparison

1. Compare dot-separated numeric components from left to right. Missing trailing
   components compare as zero, so `2.4` equals `2.4.0`.
2. If numeric components are equal, compare suffix stage:
   `alpha < beta < rc < release`.
3. Within the same stage, compare the numeric suffix. Single-letter vendor
   suffixes such as OpenSSL's `k` are treated as ordered release suffixes.
4. Ignore opaque build tails for ordering.

The lower bound is inclusive. The upper bound is inclusive unless
`version_max_exclusive` is true.

## Banner extraction and fail-closed behavior

For a range entry, the matcher first requires the case-insensitive service
substring, then extracts version-shaped tokens from that banner and matches if
any token parses inside the range. Malformed tokens are ignored; they never
fall back to a numeric prefix. This prevents a banner such as `Apache/2.x.49`
from matching a `2.x` range.

Construction rejects malformed bounds, an inverted range, an empty exclusive
range, `version_max_exclusive` without `version_max`, and prefix/range
ambiguity. A malformed range therefore cannot become a permissive runtime
filter.

Entries that still use `version_prefix` preserve the old exact behavior:
service substring plus a case-sensitive literal substring check. Entries with
no version constraint match on service alone.

## Why this is only a filter

Version matching selects a verification probe that may be worth trying. It
does not establish that the target is vulnerable, does not produce a Fact, and
does not affect graph completion. The worker must still run the probe and
submit evidence-backed observations through the normal protocol.
