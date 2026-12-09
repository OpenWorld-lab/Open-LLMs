// Package sys detecta o que a maquina tem: CPU, RAM e disco.
package sys

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Info struct {
	CPU      string
	Threads  int
	RAMGB    float64
	FreeGB   float64
	OS, Arch string
}

func Detect(dir string) Info {
	return Info{
		CPU:     cpuName(),
		Threads: runtime.NumCPU(),
		RAMGB:   float64(totalRAM()) / (1 << 30),
		FreeGB:  float64(freeDisk(dir)) / (1 << 30),
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
	}
}

// Home e a pasta onde o Open-LLMs guarda o motor e os modelos.
func Home() string {
	if d := os.Getenv("OPEN_LLMS_HOME"); d != "" {
		return d
	}
	h, err := os.UserHomeDir()
	if err != nil {
		h = "."
	}
	return filepath.Join(h, ".open-llms")
}

// ShortCPU tira do nome do processador o que so polui: "13th Gen Intel(R)
// Core(TM) i5-13420H" vira "Intel Core i5-13420H".
func ShortCPU(s string) string {
	for _, junk := range []string{"(R)", "(TM)", "CPU", "Processor", "13th Gen ", "12th Gen ", "14th Gen ", "11th Gen "} {
		s = strings.ReplaceAll(s, junk, "")
	}
	return strings.Join(strings.Fields(s), " ")
}
