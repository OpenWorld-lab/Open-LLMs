// gen: gera texto guloso a partir de um prompt cru (para comparar com o llama.cpp).
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime/pprof"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
	"github.com/OpenWorld-lab/Open-LLMs/model"
	"github.com/OpenWorld-lab/Open-LLMs/tokenizer"
)

func main() {
	n := flag.Int("n", 16, "tokens a gerar")
	threads := flag.Int("t", 0, "threads")
	prof := flag.String("cpuprofile", "", "arquivo de perfil")
	flag.Parse()
	if *prof != "" {
		f, _ := os.Create(*prof)
		pprof.StartCPUProfile(f)
		defer pprof.StopCPUProfile()
	}
	g, err := gguf.Open(flag.Arg(0))
	if err != nil {
		panic(err)
	}
	tk, _ := tokenizer.New(g)
	m, err := model.Load(g, 512, *threads)
	if err != nil {
		panic(err)
	}
	ids := tk.Encode(flag.Arg(1), true, true)
	fmt.Println("prompt ids:", ids)
	t0 := time.Now()
	var logits []float32
	for i, id := range ids {
		logits, err = m.Forward(id, i == len(ids)-1)
		if err != nil {
			panic(err)
		}
	}
	tp := time.Since(t0)
	s := model.NewSampler(0, 0, 0, 1)
	var out []int32
	t1 := time.Now()
	for i := 0; i < *n; i++ {
		id := s.Sample(logits)
		out = append(out, id)
		fmt.Fprint(os.Stdout, tk.Piece(id))
		if logits, err = m.Forward(id, true); err != nil {
			panic(err)
		}
	}
	td := time.Since(t1)
	fmt.Println()
	fmt.Println("gerados:", out)
	fmt.Printf("prompt: %.2f tok/s | geracao: %.2f tok/s\n", float64(len(ids))/tp.Seconds(), float64(*n)/td.Seconds())
}
