//go:build !windows && !linux && !darwin

package sysinfo

func totalMemory() uint64 { return 0 }
