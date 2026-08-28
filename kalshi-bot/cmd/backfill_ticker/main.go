package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"rfqbot/internal/config"
	"rfqbot/internal/db"

	"github.com/joho/godotenv"
)

type DebugData struct {
	Orders struct {
		Orders []struct {
			ClientOrderID string `json:"client_order_id"`
			Ticker        string `json:"ticker"`
		} `json:"orders"`
	} `json:"orders"`
}

func main() {
	_ = godotenv.Load()

	// Read the JSON file
	fileBytes, err := os.ReadFile("debug_fills.json")
	if err != nil {
		log.Fatalf("failed to read debug_fills.json: %v", err)
	}

	var data DebugData
	if err := json.Unmarshal(fileBytes, &data); err != nil {
		log.Fatalf("failed to parse JSON: %v", err)
	}

	cfg, err := config.FromEnv()
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DBURL)
	if err != nil {
		log.Fatalf("failed to connect to DB: %v", err)
	}
	defer pool.Close()

	updatedCount := 0
	for _, order := range data.Orders.Orders {
		if order.ClientOrderID == "" || order.Ticker == "" {
			continue
		}
		parts := strings.Split(order.ClientOrderID, ":")
		if len(parts) != 3 || parts[0] != "quote" {
			continue
		}
		quoteID := parts[2]

		// Update database
		query := `UPDATE fill_log SET market_ticker = $1 WHERE quote_id = $2`
		res, err := pool.Exec(ctx, query, order.Ticker, quoteID)
		if err != nil {
			log.Printf("Failed to update quote_id %s: %v", quoteID, err)
			continue
		}
		rowsAffected := res.RowsAffected()
		if rowsAffected > 0 {
			fmt.Printf("Updated quote_id %s -> market_ticker %s (%d rows)\n", quoteID, order.Ticker, rowsAffected)
			updatedCount++
		}
	}

	fmt.Printf("Successfully updated %d records in the database.\n", updatedCount)
}
