// Package importer converts untrusted Pine text to validated strategy data.
// Neither Pine nor model output is executed. Identity comes from the source:
// Definition.Name is the strategy title; Definition.Source is zero on return.
// Callers must fill trusted Source metadata before validating, storing or using
// the definition. Rules are rendered using internal validation-only provenance.
//
// Deterministic vocabulary, input, direction checks and risk derivation do not
// prove semantic equivalence. They do not verify comparisons, operand order,
// parameter bindings inside expressions, history offsets, selector orientation,
// or side expression meaning. Risk ATR, factors and flags come from the scan.
// Commission is not modeled. Describe renders params by value, so equal-valued
// bindings can look identical. Callers
// must present Result.Rules for human confirmation before activation.
// Import performs no caching, persistence, order placement or logging.
package importer
