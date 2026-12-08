// tokcheck tokeniza um texto e imprime os ids (para comparar com o llama.cpp).
package main

import (
	"fmt"
	"os"

	"github.com/OpenWorld-lab/Open-LLMs/gguf"
	"github.com/OpenWorld-lab/Open-LLMs/tokenizer"
)

func main() {
	g, err := gguf.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	t, err := tokenizer.New(g)
	if err != nil {
		panic(err)
	}
	ids := t.Encode(os.Args[2], true, true)
	fmt.Println(ids)
	fmt.Printf("%q\n", t.Decode(ids))
}
