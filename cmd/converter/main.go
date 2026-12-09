// converter: transforma uma pasta do Hugging Face num GGUF (uso de teste).
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/OpenWorld-lab/Open-LLMs/convert"
)

func main() {
	q := flag.String("q", "q8_0", "compressao: q8_0, q4_0 ou f16")
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Println("uso: converter [-q q8_0] <pasta> <saida.gguf>")
		os.Exit(2)
	}
	err := convert.Convert(convert.Options{Dir: flag.Arg(0), Out: flag.Arg(1), Type: *q,
		Progress: func(d, t int) { fmt.Printf("\r%d/%d tensores", d, t) }})
	fmt.Println()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
