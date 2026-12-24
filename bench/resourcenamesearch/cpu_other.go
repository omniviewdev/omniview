//go:build !unix && !windows

package main

func processCPU() (int64, bool) { return 0, false }
