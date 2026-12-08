//go:build windows

package gguf

import (
	"os"
	"syscall"
	"unsafe"
)

type mmap struct {
	data []byte
	h    syscall.Handle
	addr uintptr
}

func mapFile(f *os.File, size int64) (*mmap, error) {
	h, err := syscall.CreateFileMapping(syscall.Handle(f.Fd()), nil, syscall.PAGE_READONLY, uint32(size>>32), uint32(size), nil)
	if err != nil {
		return nil, os.NewSyscallError("CreateFileMapping", err)
	}
	addr, err := syscall.MapViewOfFile(h, syscall.FILE_MAP_READ, 0, 0, uintptr(size))
	if err != nil {
		syscall.CloseHandle(h)
		return nil, os.NewSyscallError("MapViewOfFile", err)
	}
	data := unsafe.Slice((*byte)(unsafe.Pointer(addr)), size)
	return &mmap{data: data, h: h, addr: addr}, nil
}

func (m *mmap) close() error {
	syscall.UnmapViewOfFile(m.addr)
	return syscall.CloseHandle(m.h)
}
