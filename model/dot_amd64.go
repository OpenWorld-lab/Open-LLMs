//go:build amd64

package model

import (
	"unsafe"

	"golang.org/x/sys/cpu"
)

//go:noescape
func dotQ4_0AVX2(row *byte, xq *q8, nb int) float32

var hasAVX2 = cpu.X86.HasAVX2 && cpu.X86.HasFMA

func init() {
	if hasAVX2 {
		dotQ4_0 = func(row []byte, xq []q8) float32 {
			if len(xq) == 0 {
				return 0
			}
			_ = row[len(xq)*18-1]
			return dotQ4_0AVX2(unsafe.SliceData(row), &xq[0], len(xq))
		}
	}
}
