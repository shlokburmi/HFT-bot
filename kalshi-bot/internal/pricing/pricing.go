package pricing

import (
	"context"
	"fmt"

	"rfqbot/internal/config"
)

// MVELeg represents a single leg in a parlay RFQ.
type MVELeg struct {
	MarketTicker string `json:"market_ticker"`
	EventTicker  string `json:"event_ticker"`
	Side         string `json:"side"`
	// Additional Analytics
	Odds         string `json:"odds,omitempty"`
	ImpliedProb  string `json:"implied_prob,omitempty"`
	OverallEdge  string `json:"overall_edge,omitempty"`
	OverallFair  string `json:"overall_fair,omitempty"`
	QuotedProb   string `json:"quoted_prob,omitempty"`
}

// RFQInput is a minimal view of an RFQ for pricing.
type RFQInput struct {
	ID                 string
	MarketTicker       string
	EventTicker        string
	TargetCostDollars  string
	ContractsFP        string
	MVECollection      string
	MVESelectedLegs    []MVELeg
	IsHVM              bool
}

// Engine returns yes/no bid dollar strings for CreateQuote.
type Engine interface {
	Price(ctx context.Context, r RFQInput) (yesBid, noBid string, legs []MVELeg, err error)
}

// VigProvider abstraction to allow fetching dynamic Vig from Redis.
type VigProvider interface {
	GetVig(ctx context.Context, legCount int) int
}

func NewEngine(cfg *config.Config, pc *PriceCache, vig VigProvider) (Engine, error) {
	switch cfg.Strategy {
	case "noop":
		return noopEngine{}, nil
	case "fixed":
		return fixedEngine{yes: cfg.FixedYesBid, no: cfg.FixedNoBid}, nil
	case "market":
		return NewMarketEngine(cfg, pc, vig), nil
	default:
		return nil, fmt.Errorf("unknown KALSHI_STRATEGY %q", cfg.Strategy)
	}
}

type noopEngine struct{}

func (noopEngine) Price(ctx context.Context, r RFQInput) (string, string, []MVELeg, error) {
	return "", "", nil, fmt.Errorf("noop strategy: no quote")
}

type fixedEngine struct {
	yes, no string
}

func (f fixedEngine) Price(ctx context.Context, r RFQInput) (string, string, []MVELeg, error) {
	if f.yes == "" || f.no == "" {
		return "", "", nil, fmt.Errorf("fixed strategy: empty bids")
	}
	return f.yes, f.no, r.MVESelectedLegs, nil
}
