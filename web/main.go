package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	addr := flag.String("addr", "", "address to listen on (default 127.0.0.1:8080, or :$PORT)")
	flag.Parse()

	cfg, err := loadConfig()
	if *addr != "" {
		cfg.Addr = *addr
		if err == nil && cfg.Password == "" && !isLoopback(cfg.Addr) {
			err = fmt.Errorf("LOFT_PASSWORD is required when listening on %s", cfg.Addr)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "loft-web:", err)
		os.Exit(1)
	}
	r2, err := NewR2(cfg.Endpoint, cfg.Bucket, cfg.AccessKey, cfg.SecretKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "loft-web:", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           NewServer(cfg, r2),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No read or write timeout: uploads and zip downloads can take as long as they take.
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
