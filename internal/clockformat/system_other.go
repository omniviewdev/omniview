//go:build !darwin || !cgo || ios || server || purego

package clockformat

func system() string { return "" }
