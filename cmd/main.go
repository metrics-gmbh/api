// Copyright 2025 David Gee <me@dave.dev>
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"metrics/metrics_gmbh"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/sethvargo/go-envconfig"

	log "github.com/sirupsen/logrus"
)

// WebVisit represents an incoming web analytics event
type WebVisit struct {
	Session          string   `json:"session"`
	PageUrl          string   `json:"pageUrl"`
	RegisteredDomain string   `json:"registeredDomain"`
	IpAddress        string   `json:"ipAddress"`
	Country          string   `json:"country"`
	BGPASN           string   `json:"asn"`
	BGPASNName       string   `json:"asnName"`
	IpType           string   `json:"ipType"`
	BrowserInfo      string   `json:"browserInfo"`
	ScriptVersion    string   `json:"scriptVersion"`
	TimeStamp        string   `json:"timeStamp"`
	TrafficSource    string   `json:"trafficSource"`
	UTMParams        []string `json:"utmParams"`
}

// IPInfo represents geolocation data for an IP range
type IPInfo struct {
	StartIP       string `json:"start_ip"`
	EndIP         string `json:"end_ip"`
	Country       string `json:"country"`
	CountryName   string `json:"country_name"`
	Continent     string `json:"continent"`
	ContinentName string `json:"continent_name"`
	ASN           string `json:"asn"`
	ASName        string `json:"as_name"`
	ASDomain      string `json:"as_domain"`
}

// IPInfoDB holds the in-memory IP geolocation database
type IPInfoDB struct {
	Entries []IPInfo
}

func loadIPInfoDB(filename string) (*IPInfoDB, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var entries []IPInfo
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var entry IPInfo
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			log.Warnf("Error parsing IP info JSON: %v", err)
			continue
		}
		entries = append(entries, entry)
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	log.Infof("Loaded %d IP ranges into database", len(entries))
	return &IPInfoDB{Entries: entries}, nil
}

func (db *IPInfoDB) lookupIP(ip net.IP) (*IPInfo, error) {
	for _, entry := range db.Entries {
		startIP := net.ParseIP(entry.StartIP)
		endIP := net.ParseIP(entry.EndIP)

		if startIP == nil || endIP == nil {
			continue
		}

		if bytes.Compare(ip, startIP) >= 0 && bytes.Compare(ip, endIP) <= 0 {
			return &entry, nil
		}
	}
	return nil, fmt.Errorf("IP not found in database")
}

// CORS middleware for browser requests
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// Handler for GET /iplookup
func handleIPLookup(db *IPInfoDB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		ipStr := r.URL.Query().Get("ip")
		if ipStr == "" {
			http.Error(w, "Missing 'ip' query parameter", http.StatusBadRequest)
			return
		}

		ip := net.ParseIP(ipStr)
		if ip == nil {
			http.Error(w, "Invalid IP address", http.StatusBadRequest)
			return
		}

		info, err := db.lookupIP(ip)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}

		response := struct {
			Country     string `json:"country"`
			CountryName string `json:"country_name"`
			ASN         string `json:"asn"`
			ASNName     string `json:"asn_name"`
		}{
			Country:     info.Country,
			CountryName: info.CountryName,
			ASN:         info.ASN,
			ASNName:     info.ASName,
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}
}

// Handler for POST /webvisit
func handleWebVisit(cfg *ConfigData, db *IPInfoDB, nc *nats.Conn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var visit WebVisit
		if err := json.NewDecoder(r.Body).Decode(&visit); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}

		// Extract client IP from headers (reverse proxy) or connection
		if xRealIP := r.Header.Get("X-Real-IP"); xRealIP != "" {
			visit.IpAddress = xRealIP
		} else if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			// Take the first IP if there are multiple
			visit.IpAddress = strings.Split(xff, ",")[0]
		} else {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			visit.IpAddress = host
		}

		// Determine IP type
		ip := net.ParseIP(visit.IpAddress)
		if ip == nil {
			visit.IpType = "unknown"
		} else if ip.To4() != nil {
			visit.IpType = "IPv4"
		} else {
			visit.IpType = "IPv6"
		}

		// Extract and validate domain
		domain, err := metrics_gmbh.ExtractDomain(visit.RegisteredDomain)
		if err != nil {
			log.Warnf("Invalid domain: %v", err)
			http.Error(w, "Invalid domain", http.StatusBadRequest)
			return
		}

		// Check if domain is registered
		accountVal, err := metrics_gmbh.GetMetricsDomainAccount(nc, domain, cfg.DomainBucket)
		if err != nil {
			log.Errorf("Domain lookup failed: %v", err)
			http.Error(w, "Domain lookup failed", http.StatusInternalServerError)
			return
		}

		if accountVal == "" {
			log.Infof("Visit for unregistered domain: %s", domain)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"message": "domain not registered"}`))
			return
		}

		// Increment account hits
		if err := metrics_gmbh.IncrementAccountHits(nc, accountVal, cfg.AccountBucket); err != nil {
			if strings.Contains(err.Error(), "maximum hits reached") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				w.Write([]byte(`{"message": "maximum hits reached"}`))
				return
			}
			log.Errorf("Failed to increment account hits: %v", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}

		// Increment domain hits (total)
		if err := metrics_gmbh.IncrementDomainHits(nc, domain, accountVal, cfg.DomainBucket); err != nil {
			log.Errorf("Failed to increment domain hits: %v", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}

		// Increment 93-day domain hits
		if err := metrics_gmbh.IncrementDomainHits93Day(nc, domain, accountVal, cfg.DomainBucket93days); err != nil {
			log.Errorf("Failed to increment 93-day hits: %v", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}

		// Add timestamp and geolocation
		timeNow := time.Now().UTC()
		visit.TimeStamp = timeNow.Format("2006-01-02T15:04:05")

		if ip != nil {
			if info, err := db.lookupIP(ip); err == nil {
				visit.Country = info.Country
				visit.BGPASN = info.ASN
				visit.BGPASNName = info.ASName
			}
		}

		// Publish to NATS JetStream
		visitJSON, err := json.Marshal(visit)
		if err != nil {
			log.Errorf("Failed to marshal visit: %v", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}

		// Subject format: metrics.webvisit.MM.YY.domain
		subject := fmt.Sprintf("metrics.webvisit.%s.%s.%s",
			timeNow.Format("01"), timeNow.Format("06"), domain)

		js, err := nc.JetStream()
		if err != nil {
			log.Errorf("JetStream error: %v", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}

		if _, err := js.Publish(subject, visitJSON); err != nil {
			log.Errorf("Failed to publish visit: %v", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"message": "visit registered"}`))
	}
}

func main() {
	log.SetFormatter(&log.TextFormatter{
		DisableColors: false,
		FullTimestamp: true,
	})

	var cfg ConfigData

	// Parse command line flags
	configFile := flag.String("config", "", "Path to config file (TOML)")
	flag.Parse()

	// Load configuration
	if *configFile != "" {
		if err := cfg.Get(*configFile); err != nil {
			log.Fatalf("Failed to load config file: %v", err)
		}
		log.Info("Config loaded from file")
	} else {
		if err := envconfig.Process(context.Background(), &cfg); err != nil {
			log.Fatalf("Failed to load config from environment: %v", err)
		}
		if cfg.IsEmpty() {
			log.Fatal("No configuration found in environment variables")
		}
		log.Info("Config loaded from environment")
	}

	// Set log level
	switch cfg.LogLevel {
	case "debug":
		log.SetLevel(log.DebugLevel)
	case "info":
		log.SetLevel(log.InfoLevel)
	case "warn":
		log.SetLevel(log.WarnLevel)
	case "error":
		log.SetLevel(log.ErrorLevel)
	default:
		log.SetLevel(log.InfoLevel)
	}

	// Load IP geolocation database
	db, err := loadIPInfoDB(cfg.IPInfoFile)
	if err != nil {
		log.Fatalf("Failed to load IP database: %v", err)
	}

	// Connect to NATS
	nc, err := nats.Connect(cfg.NATSUrl,
		nats.Name(cfg.ServerID),
		nats.UserJWTAndSeed(cfg.NATSJWT, cfg.NATSSeed),
		nats.ReconnectWait(2*time.Second),
		nats.MaxReconnects(-1),
	)
	if err != nil {
		log.Fatalf("Failed to connect to NATS: %v", err)
	}
	defer nc.Close()
	log.Info("Connected to NATS")

	// Set up HTTP routes
	mux := http.NewServeMux()
	mux.Handle("/iplookup", handleIPLookup(db))
	mux.Handle("/webvisit", handleWebVisit(&cfg, db, nc))

	// Wrap with CORS middleware
	handler := corsMiddleware(mux)

	// Create HTTP server
	server := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigChan
		log.Info("Shutting down...")
		shutdownCtx, shutdownCancel := context.WithTimeout(ctx, 10*time.Second)
		defer shutdownCancel()
		server.Shutdown(shutdownCtx)
	}()

	// Start server
	log.Infof("Starting server on port %s", cfg.Port)
	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatalf("Server error: %v", err)
	}

	log.Info("Server stopped")
}
