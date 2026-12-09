// gen: gera texto guloso a partir de um prompt cru (para comparar com o llama.cpp).
package main

import (
	"flag"
	"fmt"
	"math"
	"os"
	"runtime/pprof"
	"strings"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
	"github.com/OpenWorld-lab/Open-LLMs/model"
	"github.com/OpenWorld-lab/Open-LLMs/tokenizer"
)

func main() {
	n := flag.Int("n", 16, "tokens a gerar")
	threads := flag.Int("t", 0, "threads")
	prof := flag.String("cpuprofile", "", "arquivo de perfil")
	lp := flag.Bool("lp", false, "mostra o logprob dos 2 melhores tokens a cada passo")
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
	m, err := model.Open(g, 512, *threads)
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
		if *lp {
			printTop2(logits)
		}
		fmt.Fprint(os.Stdout, tk.Piece(id))
		if logits, err = m.Forward(id, true); err != nil {
			panic(err)
		}
	}
	td := time.Since(t1)
	fmt.Println()
	fmt.Println("gerados:", out)
	if *lp {
		fmt.Println("lp:", strings.TrimSpace(lpLine.String()))
	}
	fmt.Printf("prompt: %.2f tok/s | geracao: %.2f tok/s\n", float64(len(ids))/tp.Seconds(), float64(*n)/td.Seconds())
}

var lpLine strings.Builder

// printTop2 guarda "id:logprob,id:logprob" dos dois melhores tokens.
func printTop2(l []float32) {
	mx := l[0]
	for _, v := range l {
		mx = max(mx, v)
	}
	var sum float64
	for _, v := range l {
		sum += math.Exp(float64(v - mx))
	}
	lse := float64(mx) + math.Log(sum)
	a, b := 0, 1
	if l[b] > l[a] {
		a, b = b, a
	}
	for i := 2; i < len(l); i++ {
		if l[i] > l[a] {
			a, b = i, a
		} else if l[i] > l[b] {
			b = i
		}
	}
	fmt.Fprintf(&lpLine, "%d:%.4f,%d:%.4f ", a, float64(l[a])-lse, b, float64(l[b])-lse)
}
