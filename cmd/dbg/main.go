package main

import (
	"fmt"
	"math"
	"os"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
)

func stats(name string, v []float32) {
	var mn, ss float64
	for _, x := range v {
		mn += float64(x)
		ss += float64(x) * float64(x)
	}
	n := float64(len(v))
	fmt.Printf("%-32s n=%-6d mean=%9.4f rms=%9.4f first=%v\n", name, len(v), mn/n, math.Sqrt(ss/n), v[:4])
}

func main() {
	g, _ := gguf.Open(os.Args[1])
	for _, n := range []string{"output_norm.weight", "rope_freqs.weight", "blk.0.attn_norm.weight", "blk.0.attn_q_norm.weight", "blk.0.attn_k_norm.weight", "blk.0.post_attention_norm.weight", "blk.0.layer_output_scale.weight", "blk.5.layer_output_scale.weight", "blk.47.layer_output_scale.weight", "blk.5.attn_q_norm.weight"} {
		t := g.Tensors[n]
		b := t.Data
		v := make([]float32, len(b)/4)
		for i := range v {
			v[i] = math.Float32frombits(uint32(b[4*i]) | uint32(b[4*i+1])<<8 | uint32(b[4*i+2])<<16 | uint32(b[4*i+3])<<24)
		}
		stats(n, v)
	}
	rf := g.Tensors["rope_freqs.weight"].Data
	fmt.Println(rf[0:8], "...", rf[len(rf)-8:])
}
