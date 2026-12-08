// ggufdump mostra os metadados e tensores de um arquivo GGUF.
package main

import (
	"fmt"
	"os"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

func main() {
	g, err := gguf.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer g.Close()
	for _, k := range g.SortedKeys() {
		v := g.Meta[k]
		if a, ok := v.([]any); ok {
			if len(a) > 8 {
				fmt.Printf("%s = [%d itens] %v ...\n", k, len(a), a[:8])
				continue
			}
		}
		fmt.Printf("%s = %v\n", k, v)
	}
	for _, n := range g.Order {
		t := g.Tensors[n]
		fmt.Printf("T %-40s %-5s %v\n", n, t.Type, t.Dims)
	}
}
