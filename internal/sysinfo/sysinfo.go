// Package sysinfo detects machine resources for the local node.
package sysinfo

// TotalMemory returns the physical memory of this machine in bytes, or 0 if
// it cannot be determined.
func TotalMemory() uint64 { return totalMemory() }
