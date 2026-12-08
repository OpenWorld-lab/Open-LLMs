//go:build !windows

package gguf

import (
	"os"
	"syscall"
)

type mmap struct{ data []byte }

func mapFile(f *os.File, size int64) (*mmap, error) {
	b, err := syscall.Mmap(int(f.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, os.NewSyscallError("mmap", err)
	}
	return &mmap{data: b}, nil
}

func (m *mmap) close() error { return syscall.Munmap(m.data) }
