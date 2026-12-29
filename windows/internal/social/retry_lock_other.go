//go:build !windows && !linux

package social

import "os"

// Remaining systems can install packs without retaining partial downloads.
func lockRetryFile(*os.File) bool  { return false }
func retryFreeBytes(string) uint64 { return 0 }
func retryDiskFull(error) bool     { return false }
