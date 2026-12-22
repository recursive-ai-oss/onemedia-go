// Package container holds what every container reader of this module shares:
// tracks, packets, limits, errors and the [Demuxer] contract.
//
// Most programs need only the parent package, onemedia, which detects the
// container and re-exports these types under the same names. Use this package
// directly together with a single format package to link no other format.
package container
