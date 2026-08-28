package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"strconv"
	"time"

	"rfqbot/internal/auth"
	"rfqbot/internal/config"

	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	cfg, err := config.FromEnv()
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	signer, err := auth.NewSigner(cfg.PrivateKeyPath, cfg.APIKeyID)
	if err != nil {
		log.Fatalf("auth error: %v", err)
	}

	hc := &http.Client{}

	doRequest := func(method, path string) ([]byte, error) {
		req, err := http.NewRequestWithContext(context.Background(), method, cfg.RESTBase+path, nil)
		if err != nil {
			return nil, err
		}

		signPath := path
		if idx := strings.Index(signPath, "?"); idx != -1 {
			signPath = signPath[:idx]
		}

		timestampMs := strconv.FormatInt(time.Now().UnixMilli(), 10)
		signature, err := signer.SignREST(timestampMs, method, "/trade-api/v2"+signPath)
		if err != nil {
			return nil, err
		}

		req.Header.Set("KALSHI-ACCESS-KEY", cfg.APIKeyID)
		req.Header.Set("KALSHI-ACCESS-SIGNATURE", signature)
		req.Header.Set("KALSHI-ACCESS-TIMESTAMP", timestampMs)
		req.Header.Set("Content-Type", "application/json")

		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
		}

		return body, nil
	}

	results := make(map[string]interface{})

	log.Println("Fetching /portfolio/fills...")
	fillsBody, err := doRequest(http.MethodGet, "/portfolio/fills?limit=100")
	if err != nil {
		log.Printf("Error fetching fills: %v", err)
	} else {
		var fills interface{}
		_ = json.Unmarshal(fillsBody, &fills)
		results["fills"] = fills
	}

	log.Println("Fetching /portfolio/orders...")
	ordersBody, err := doRequest(http.MethodGet, "/portfolio/orders?limit=100")
	if err != nil {
		log.Printf("Error fetching orders: %v", err)
	} else {
		var orders interface{}
		_ = json.Unmarshal(ordersBody, &orders)
		results["orders"] = orders
	}

	log.Println("Fetching /portfolio/settlements...")
	settlementsBody, err := doRequest(http.MethodGet, "/portfolio/settlements?limit=100")
	if err != nil {
		log.Printf("Error fetching settlements: %v", err)
	} else {
		var settlements interface{}
		_ = json.Unmarshal(settlementsBody, &settlements)
		results["settlements"] = settlements
	}

	log.Println("Fetching /portfolio/ledger...")
	ledgerBody, err := doRequest(http.MethodGet, "/portfolio/ledger?limit=100")
	if err != nil {
		log.Printf("Error fetching ledger: %v", err)
	} else {
		var ledger interface{}
		_ = json.Unmarshal(ledgerBody, &ledger)
		results["ledger"] = ledger
	}

	log.Println("Fetching /portfolio/balance...")
	balanceBody, err := doRequest(http.MethodGet, "/portfolio/balance")
	if err != nil {
		log.Printf("Error fetching balance: %v", err)
	} else {
		var balance interface{}
		_ = json.Unmarshal(balanceBody, &balance)
		results["balance"] = balance
	}

	outFile, err := os.Create("debug_fills.json")
	if err != nil {
		log.Fatalf("Error creating output file: %v", err)
	}
	defer outFile.Close()

	enc := json.NewEncoder(outFile)
	enc.SetIndent("", "  ")
	if err := enc.Encode(results); err != nil {
		log.Fatalf("Error encoding JSON: %v", err)
	}

	log.Println("Saved responses to debug_fills.json successfully!")
}
