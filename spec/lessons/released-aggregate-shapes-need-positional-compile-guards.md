---
format: https://specscore.org/lesson-specification
status: Enforced
---

# Lesson: Released Aggregate Shapes Need Positional Compile Guards

**Status:** Enforced
**Date:** 2026-07-30
**Owner:** codex
**Recurred:** 0

## Incident

The first M4b implementation added `ManagedEntryAttempts` to the exported
`Competition` struct even though the Feature required released aggregate data
shapes to remain source-compatible. Keyed literals and JSON round trips kept
working, but downstream unkeyed composite literals would no longer compile.

## Process gap

Compatibility tests protected application interfaces and selected command DTOs,
but did not compile the released aggregate as a positional literal. Review
therefore had to infer a Go source break from the struct diff instead of a gate
reporting it immediately.

## Check

Every exported aggregate or DTO whose shape is declared source-compatible must
have an external-package compile test containing an unkeyed composite literal
with its released field order and types. Any field addition, removal or
reordering must fail that test unless the owning specification explicitly
approves a breaking release.

## Enforcement

The external M4b compatibility suite now compiles the exact released
24-field `Competition` literal. It runs in `go test ./...`, so future aggregate
shape drift fails the normal repository gate before review.

---
*This document follows the https://specscore.org/lesson-specification*
