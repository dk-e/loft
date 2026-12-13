package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/dk-e/loft/web/drive"
)

func main() {
	addr := flag.String("addr", "", "address to listen on (default 127.0.0.1:8080, or :$PORT)")
	flag.Parse()

	cfg, err := drive.LoadConfig()
	if *addr != "" {
		cfg.Addr = *addr
	}
	if err == nil && cfg.Password == "" && !drive.IsLoopback(cfg.Addr) {
		err = fmt.Errorf("LOFT_PASSWORD is required when listening on %s (only localhost is allowed without a password)", cfg.Addr)
	}
	var handler http.Handler
	if err == nil {
		handler, err = drive.New(cfg)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "loft-web:", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	auth := "no password (localhost only)"
	if cfg.Password != "" {
		auth = "password required"
	}
	log.Printf("Loft drive for bucket %q on http://%s, %s", cfg.Bucket, displayAddr(cfg.Addr), auth)
	log.Fatal(srv.ListenAndServe())
}

func displayAddr(addr string) string {
	if len(addr) > 0 && addr[0] == ':' {
		return "localhost" + addr
	}
	return addr
}
