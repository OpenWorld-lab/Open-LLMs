//go:build !windows

package sys

// OpenedByClick: no Mac e no Linux o open-llms sempre abre por um terminal.
func OpenedByClick() bool { return false }
