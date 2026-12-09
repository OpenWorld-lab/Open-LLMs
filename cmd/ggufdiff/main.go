// ggufdiff compara dois GGUF: metadados e bytes de cada tensor.
package main

import (
	"bytes"
	"fmt"
	"os"
	"reflect"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

func main() {
	a, err := gguf.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	b, err := gguf.Open(os.Args[2])
	if err != nil {
		panic(err)
	}
	for _, k := range a.SortedKeys() {
		bv, ok := b.Meta[k]
		if !ok {
			fmt.Println("so no 1:", k)
		} else if !reflect.DeepEqual(a.Meta[k], bv) {
			s1, s2 := fmt.Sprint(a.Meta[k]), fmt.Sprint(bv)
			fmt.Printf("diferente: %s\n  1: %.120s\n  2: %.120s\n", k, s1, s2)
			if x, ok := a.Meta[k].([]any); ok {
				if y, ok := bv.([]any); ok {
					n := 0
					for i := range min(len(x), len(y)) {
						if !reflect.DeepEqual(x[i], y[i]) && n < 8 {
							fmt.Printf("    [%d] %v | %v\n", i, x[i], y[i])
							n++
						}
					}
					fmt.Println("    tamanhos", len(x), len(y))
				}
			}
		}
	}
	for _, k := range b.SortedKeys() {
		if _, ok := a.Meta[k]; !ok {
			fmt.Println("so no 2:", k)
		}
	}
	same, diff := 0, 0
	for _, n := range a.Order {
		ta, tb := a.Tensors[n], b.Tensors[n]
		if tb == nil {
			fmt.Println("tensor so no 1:", n)
			continue
		}
		if ta.Type != tb.Type || !reflect.DeepEqual(ta.Dims, tb.Dims) {
			fmt.Printf("tensor %s: %s %v vs %s %v\n", n, ta.Type, ta.Dims, tb.Type, tb.Dims)
			diff++
			continue
		}
		if bytes.Equal(ta.Data, tb.Data) {
			same++
		} else {
			nd := 0
			for i := range ta.Data {
				if ta.Data[i] != tb.Data[i] {
					nd++
				}
			}
			if diff < 10 {
				fmt.Printf("tensor %s: %d de %d bytes diferentes\n", n, nd, len(ta.Data))
			}
			diff++
		}
	}
	for _, n := range b.Order {
		if a.Tensors[n] == nil {
			fmt.Println("tensor so no 2:", n)
		}
	}
	fmt.Printf("tensores iguais: %d, diferentes: %d\n", same, diff)
}
