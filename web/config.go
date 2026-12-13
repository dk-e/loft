package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	AccountID string
	AccessKey string
	SecretKey string
	Bucket    string
	Endpoint  string
	PublicURL string
	Password  string
	Addr      string
}

// loadConfig reads LOFT_* environment variables. Anything missing is taken from the
// Loft menu bar app's settings on this Mac, so running it locally needs no setup.
func loadConfig() (Config, error) {
	c := Config{
		AccountID: os.Getenv("LOFT_R2_ACCOUNT_ID"),
		AccessKey: os.Getenv("LOFT_R2_ACCESS_KEY_ID"),
		SecretKey: os.Getenv("LOFT_R2_SECRET_ACCESS_KEY"),
		Bucket:    os.Getenv("LOFT_R2_BUCKET"),
		Endpoint:  os.Getenv("LOFT_R2_ENDPOINT"),
		PublicURL: os.Getenv("LOFT_PUBLIC_URL"),
		Password:  os.Getenv("LOFT_PASSWORD"),
		Addr:      os.Getenv("LOFT_ADDR"),
	}
	if c.Addr == "" {
		if port := os.Getenv("PORT"); port != "" { // set by most hosting platforms
			c.Addr = ":" + port
		} else {
			c.Addr = "127.0.0.1:8080"
		}
	}

	if app, ok := loadAppSettings(); ok {
		fill := func(dst *string, src string) {
			if *dst == "" {
				*dst = src
			}
		}
		fill(&c.AccountID, app.AccountID)
		fill(&c.AccessKey, app.AccessKeyID)
		fill(&c.SecretKey, app.SecretAccessKey)
		fill(&c.Bucket, app.Bucket)
		fill(&c.PublicURL, app.PublicURL)
	}

	if c.Endpoint == "" && c.AccountID != "" {
		c.Endpoint = "https://" + c.AccountID + ".r2.cloudflarestorage.com"
	}
	c.PublicURL = strings.TrimRight(strings.TrimSpace(c.PublicURL), "/")

	var missing []string
	for name, v := range map[string]string{
		"LOFT_R2_ACCOUNT_ID (or LOFT_R2_ENDPOINT)": c.Endpoint,
		"LOFT_R2_ACCESS_KEY_ID":                    c.AccessKey,
		"LOFT_R2_SECRET_ACCESS_KEY":                c.SecretKey,
		"LOFT_R2_BUCKET":                           c.Bucket,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return c, fmt.Errorf("missing settings: %s", strings.Join(missing, ", "))
	}
	if c.Password == "" && !isLoopback(c.Addr) {
		return c, errors.New("LOFT_PASSWORD is required when listening on " + c.Addr +
			" (only localhost is allowed without a password)")
	}
	return c, nil
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type appSettings struct {
	AccountID       string `json:"accountID"`
	AccessKeyID     string `json:"accessKeyID"`
	SecretAccessKey string `json:"secretAccessKey"`
	Bucket          string `json:"bucket"`
	PublicURL       string `json:"publicURL"`
}

func loadAppSettings() (appSettings, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return appSettings{}, false
	}
	data, err := os.ReadFile(filepath.Join(home, "Library", "Application Support", "Loft", "config.json"))
	if err != nil {
		return appSettings{}, false
	}
	var s appSettings
	return s, json.Unmarshal(data, &s) == nil
}
