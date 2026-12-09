package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/OpenWorld-lab/Open-LLMs/internal/api"
	"github.com/OpenWorld-lab/Open-LLMs/internal/runner"
	"github.com/OpenWorld-lab/Open-LLMs/internal/sys"
)

// runAPI liga o servidor das IAs. Com --com-o-app, desliga sozinho quando o
// app que o abriu fecha (a entrada padrao acaba), para nao ficar IA
// carregada esquecida na RAM.
func runAPI(r runner.Runner, info sys.Info, args []string) error {
	port, withApp := 11435, false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--porta", "--port":
			if i+1 >= len(args) {
				return fmt.Errorf("falta o numero depois de %s", args[i])
			}
			p, err := strconv.Atoi(args[i+1])
			if err != nil || p < 0 || p > 65535 {
				return fmt.Errorf("porta invalida: %s", args[i+1])
			}
			port = p
			i++
		case "--com-o-app":
			withApp = true
		default:
			return fmt.Errorf("opcao desconhecida: %s", args[i])
		}
	}
	s := api.New(r, info, version)
	ln, err := s.Listen(port)
	if err != nil {
		return fmt.Errorf("nao consegui abrir a porta %d (outro programa usando?): %w", port, err)
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	stop := make(chan struct{}, 1)
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt)
		<-c
		stop <- struct{}{}
	}()
	if withApp {
		go func() {
			io.Copy(io.Discard, os.Stdin)
			stop <- struct{}{}
		}()
	}
	go func() {
		<-stop
		srv.Close()
	}()
	fmt.Printf("Open-LLMs API em http://%s/v1 (Ctrl+C para parar)\n", ln.Addr())
	err = srv.Serve(ln)
	s.Close()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}
