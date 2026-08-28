package pricing

import (
	"encoding/json"
	"math"
	"strconv"
	"sync"
	"time"
)

// Price holds the best available prices for a market.
type Price struct {
	BestYesBid int
	BestYesAsk int
	UpdatedAt  time.Time
}

// marketBook tracks the full depth of a single market's order book.
type marketBook struct {
	Bids      map[int]int // price -> quantity
	Asks      map[int]int // price -> quantity
	UpdatedAt time.Time
}

const numShards = 32

type cacheShard struct {
	mu    sync.RWMutex
	books map[string]*marketBook
}

// PriceCache maintains a real-time view of market prices using WebSocket deltas.
type PriceCache struct {
	shards [numShards]*cacheShard
}

func NewPriceCache() *PriceCache {
	pc := &PriceCache{}
	for i := 0; i < numShards; i++ {
		pc.shards[i] = &cacheShard{
			books: make(map[string]*marketBook),
		}
	}
	return pc
}

// getShard returns the shard index for a given ticker.
func (pc *PriceCache) getShard(ticker string) *cacheShard {
	var hash uint32 = 2166136261
	for i := 0; i < len(ticker); i++ {
		hash ^= uint32(ticker[i])
		hash *= 16777619
	}
	return pc.shards[hash%numShards]
}

// Get returns the latest best prices for a ticker.
func (pc *PriceCache) Get(ticker string) (Price, bool) {
	shard := pc.getShard(ticker)
	shard.mu.RLock()
	defer shard.mu.RUnlock()
	book, ok := shard.books[ticker]
	if !ok {
		return Price{}, false
	}

	res := Price{
		UpdatedAt: book.UpdatedAt,
	}
	// Find Best Bid (highest price with qty > 0)
	for p, q := range book.Bids {
		if q > 0 && p > res.BestYesBid {
			res.BestYesBid = p
		}
	}
	// Find Best Ask (lowest price with qty > 0)
	for p, q := range book.Asks {
		if q > 0 && (res.BestYesAsk == 0 || p < res.BestYesAsk) {
			res.BestYesAsk = p
		}
	}
	return res, true
}

// Delete removes a ticker from the cache (e.g., when it settles).
func (pc *PriceCache) Delete(ticker string) {
	shard := pc.getShard(ticker)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	delete(shard.books, ticker)
}

// Prune removes market books that haven't been updated for the given duration.
func (pc *PriceCache) Prune(olderThan time.Duration) {
	now := time.Now()
	for i := 0; i < numShards; i++ {
		shard := pc.shards[i]
		shard.mu.Lock()
		for ticker, book := range shard.books {
			if now.Sub(book.UpdatedAt) > olderThan {
				delete(shard.books, ticker)
			}
		}
		shard.mu.Unlock()
	}
}

// Count returns the number of markets currently in cache.
func (pc *PriceCache) Count() int {
	count := 0
	for i := 0; i < numShards; i++ {
		shard := pc.shards[i]
		shard.mu.RLock()
		count += len(shard.books)
		shard.mu.RUnlock()
	}
	return count
}

// GetActiveTickers returns a slice of all tickers currently present in the cache.
func (pc *PriceCache) GetActiveTickers() []string {
	var tickers []string
	for i := 0; i < numShards; i++ {
		shard := pc.shards[i]
		shard.mu.RLock()
		for ticker := range shard.books {
			tickers = append(tickers, ticker)
		}
		shard.mu.RUnlock()
	}
	return tickers
}

// HandleDelta processes an orderbook_delta or orderbook_snapshot message.
// Returns the market ticker that was updated, and true if successful.
func (pc *PriceCache) HandleDelta(payload []byte) (string, bool) {
	var raw struct {
		Type string `json:"type"`
		Msg  struct {
			MarketTicker string     `json:"market_ticker"`
			YesDollarsFp [][]string `json:"yes_dollars_fp"` // Snapshot YES bids
			NoDollarsFp  [][]string `json:"no_dollars_fp"`  // Snapshot NO bids
			PriceDollars string     `json:"price_dollars"`  // Delta price
			DeltaFp      string     `json:"delta_fp"`       // Delta quantity change
			Side         string     `json:"side"`           // Delta side: "yes" or "no"
		} `json:"msg"`
	}

	if err := json.Unmarshal(payload, &raw); err != nil {
		return "", false
	}

	ticker := raw.Msg.MarketTicker
	if ticker == "" {
		return "", false
	}

	shard := pc.getShard(ticker)
	shard.mu.Lock()
	defer shard.mu.Unlock()

	book, ok := shard.books[ticker]
	if !ok {
		book = &marketBook{
			Bids: make(map[int]int),
			Asks: make(map[int]int),
		}
		shard.books[ticker] = book
	}
	book.UpdatedAt = time.Now()

	// Handle Snapshot
	if len(raw.Msg.YesDollarsFp) > 0 || len(raw.Msg.NoDollarsFp) > 0 {
		book.Bids = make(map[int]int)
		book.Asks = make(map[int]int)

		for _, item := range raw.Msg.YesDollarsFp {
			if len(item) < 2 {
				continue
			}
			price, qty, ok := parseDollarsAndQty(item[0], item[1])
			if ok {
				book.Bids[price] = qty
			}
		}

		for _, item := range raw.Msg.NoDollarsFp {
			if len(item) < 2 {
				continue
			}
			price, qty, ok := parseDollarsAndQty(item[0], item[1])
			if ok {
				// NO Bid Y is YES Ask (100 - Y)
				book.Asks[100-price] = qty
			}
		}
		return ticker, true
	}

	// Handle Delta
	if raw.Msg.PriceDollars != "" && raw.Msg.DeltaFp != "" {
		price, delta, ok := parseDollarsAndQty(raw.Msg.PriceDollars, raw.Msg.DeltaFp)
		if ok {
			if raw.Msg.Side == "yes" {
				book.Bids[price] += delta
				if book.Bids[price] <= 0 {
					delete(book.Bids, price)
				}
			} else if raw.Msg.Side == "no" {
				// NO Bid Y is YES Ask (100 - Y)
				askPrice := 100 - price
				book.Asks[askPrice] += delta
				if book.Asks[askPrice] <= 0 {
					delete(book.Asks, askPrice)
				}
			}
		}
		return ticker, true
	}

	return ticker, true
}

func parseDollarsAndQty(dollarsStr, qtyStr string) (int, int, bool) {
	d, err := strconv.ParseFloat(dollarsStr, 64)
	if err != nil {
		return 0, 0, false
	}
	q, err := strconv.ParseFloat(qtyStr, 64)
	if err != nil {
		return 0, 0, false
	}
	priceCents := int(math.Round(d * 100.0))
	qty := int(math.Round(q))
	return priceCents, qty, true
}
