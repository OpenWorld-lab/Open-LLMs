//go:build windows

package sys

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetConsoleProcessList = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// OpenedByClick diz se o open-llms foi aberto com dois cliques (no Explorer
// ou no navegador): ai o console e so dele. Aberto num terminal, o console
// tambem e do terminal.
func OpenedByClick() bool {
	var ids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), 4)
	return n == 1
}
