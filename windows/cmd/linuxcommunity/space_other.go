//go:build !linux

package main

import "errors"

// The Linux companion can be compiled for host-side tests. Windows installs
// packs through the native Harbor application and prismFree.
func packFree(string) (uint64, error) { return 0, errors.New("Linux companion required.") }
