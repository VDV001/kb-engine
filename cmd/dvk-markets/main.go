package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/marketledger"
)

func main() {
	defaultDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	port := flag.Uint("port", 8765, "порт локального отчёта")
	path := flag.String("data", filepath.Join(defaultDir, "DVK Markets Demo", "ledger.json"), "отдельный файл журнала")
	flag.Parse()
	host := fmt.Sprintf("127.0.0.1:%d", *port)
	listener, err := net.Listen("tcp", host)
	if err != nil {
		log.Fatal(err)
	}
	host = listener.Addr().String()
	handler := marketledger.NewHandler(*path)
	server := http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 15 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "Откройте отчёт по локальному адресу", http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	})}
	fmt.Printf("DVK · Маркеты · http://%s\n", host)
	log.Fatal(server.Serve(listener))
}
