package pricing

import (
	"context"
	"fmt"
	"math"
	"time"

	"rfqbot/internal/config"
)

// experimentMarketDiscountPct quotes YES below fair market for fill-rate testing.
// Set to 0 to disable. Ignored when experimentFlatYesCents > 0.
const experimentMarketDiscountPct = 0

// experimentFlatYesCents — fill-rate experiment: skip orderbook/vig/correlation math and
// quote a fixed YES price (1 = 1¢). Set to 0 to restore normal pricing, or revert this commit.
const experimentFlatYesCents = 0

type marketEngine struct {
	cfg   *config.Config
	cache *PriceCache
	vig   VigProvider
}

func NewMarketEngine(cfg *config.Config, pc *PriceCache, vig VigProvider) Engine {
	return &marketEngine{
		cfg:   cfg,
		cache: pc,
		vig:   vig,
	}
}

func (e *marketEngine) Price(ctx context.Context, r RFQInput) (string, string, []MVELeg, error) {
	legs := r.MVESelectedLegs
	if len(legs) < 2 {
		return "", "", nil, fmt.Errorf("RFQ declined: single market RFQs are not supported")
	}

	// EXPERIMENT: flat 1¢ YES — no book lookup, staleness, spread, vig, or correlation checks.
	if experimentFlatYesCents > 0 {
		enrichedLegs := make([]MVELeg, len(legs))
		copy(enrichedLegs, legs)
		yesCents := experimentFlatYesCents
		if yesCents < 1 {
			yesCents = 1
		}
		if yesCents > 99 {
			yesCents = 99
		}
		noCents := 100 - yesCents
		if len(enrichedLegs) > 0 {
			enrichedLegs[0].OverallFair = "experiment_flat"
			enrichedLegs[0].OverallEdge = "N/A"
			enrichedLegs[0].QuotedProb = fmt.Sprintf("%d¢", yesCents)
		}
		return fmt.Sprintf("%.2f", float64(yesCents)/100.0),
			fmt.Sprintf("%.2f", float64(noCents)/100.0),
			enrichedLegs, nil
	}

	// 1. Calculate the Market Cost (using Asks)
	// This is what it would cost the user to buy these legs manually from the order book.
	// Normalize legs: if MVESelectedLegs is empty, use the top-level MarketTicker
	enrichedLegs := make([]MVELeg, len(legs))
	copy(enrichedLegs, legs)

	marketBuyProb := 1.0

	for i, leg := range legs {
		ticker := leg.MarketTicker
		side := leg.Side

		priceData, ok := e.cache.Get(ticker)
		if !ok {
			return "", "", nil, fmt.Errorf("cache miss for ticker: %s", ticker)
		}

		// GUARD: Staleness Check
		// If data is older than 30 seconds, we don't trust it.
		if time.Since(priceData.UpdatedAt) > 30*time.Second {
			return "", "", nil, fmt.Errorf("stale data for ticker %s (age: %v)", ticker, time.Since(priceData.UpdatedAt))
		}

		// GUARD: Spread Check
		// If the gap between Bid and Ask is too wide, the market is illiquid.
		spread := priceData.BestYesAsk - priceData.BestYesBid
		if spread > 15 {
			return "", "", nil, fmt.Errorf("wide spread for ticker %s (spread: %d)", ticker, spread)
		}

		var legAsk float64
		if side == "yes" {
			// If user wants YES, they would have to pay the Ask price.
			if priceData.BestYesAsk == 0 {
				return "", "", nil, fmt.Errorf("no ask for ticker: %s", ticker)
			}
			legAsk = float64(priceData.BestYesAsk) / 100.0
		} else {
			// If user wants NO, they are effectively selling YES.
			// To 'buy' NO, they look at the Best Bid for YES and hit it.
			if priceData.BestYesBid == 0 {
				return "", "", nil, fmt.Errorf("no bid for ticker: %s", ticker)
			}
			legAsk = 1.0 - (float64(priceData.BestYesBid) / 100.0)
		}
		
		enrichedLegs[i].ImpliedProb = fmt.Sprintf("%.1f%%", legAsk*100.0)
		enrichedLegs[i].Odds = probToAmericanOdds(legAsk)

		marketBuyProb *= legAsk
	}

	// 2. The "Market Price" in cents
	marketPriceCents := marketBuyProb * 100.0

	// 3. Correlation Detection Engine
	correlation := DetectCorrelation(enrichedLegs)
	
	if correlation.ShouldDecline {
		return "", "", nil, fmt.Errorf("RFQ declined due to correlation policy: %s", correlation.Reason)
	}

	// Calculate the spread deduction (vig + correlation penalty).
	baseVigPct := float64(e.calculateVig(ctx, len(r.MVESelectedLegs)))
	vigCents := marketPriceCents * (baseVigPct / 100.0)
	corrAdj := marketPriceCents * (correlation.VigMultiplier - 1.0) * 0.5
	totalDeduction := int(math.Round(vigCents + corrAdj))

	contracts := 0.0
	fmt.Sscanf(r.ContractsFP, "%f", &contracts)

	var yesBidCents, noBidCents int
	if experimentMarketDiscountPct > 0 {
		// EXPERIMENT: user pays less than fair book-implied YES (we absorb the discount).
		yesBidCents = int(math.Floor(marketPriceCents * (1.0 - experimentMarketDiscountPct/100.0)))
		noBidCents = 100 - yesBidCents
	} else {
		// Two-sided bid-ask spread: subtract deduction from BOTH sides.
		// yesBid = what we bid to BUY yes (below fair → we underpay if filled)
		// noBid  = what we bid to BUY no  (below fair → customer overpays for YES)
		fairNoCents := 100.0 - marketPriceCents
		yesBidCents = int(math.Floor(marketPriceCents)) - totalDeduction
		noBidCents = int(math.Floor(fairNoCents)) - totalDeduction

		// Large bet surcharge
		betSizeCents := contracts * float64(100-noBidCents) // customer YES cost
		if betSizeCents > 250000 {
			totalDeduction = int(float64(totalDeduction) * 1.5)
			yesBidCents = int(math.Floor(marketPriceCents)) - totalDeduction
			noBidCents = int(math.Floor(fairNoCents)) - totalDeduction
		}
	}

	// ENFORCE floors and caps
	// YES bid floor: 1¢ minimum
	if yesBidCents < 1 {
		yesBidCents = 1
	}
	// YES bid cap: 99¢ maximum (NO must be at least 1¢)
	if yesBidCents > 99 {
		yesBidCents = 99
	}
	// NO bid floor: 1¢ minimum
	if noBidCents < 1 {
		noBidCents = 1
	}
	// NO bid cap: 99¢ maximum (YES must be at least 1¢)
	if noBidCents > 99 {
		noBidCents = 99
	}

	// Hard negative-edge safety gate
	customerYesCost := 100 - noBidCents
	edgeCents := float64(customerYesCost) - marketPriceCents
	if edgeCents < 0 {
		return "", "", nil, fmt.Errorf("decline: negative edge (%.2f%%)", edgeCents)
	}

	yesBidDollars := fmt.Sprintf("%.2f", float64(yesBidCents)/100.0)
	noBidDollars := fmt.Sprintf("%.2f", float64(noBidCents)/100.0)

	// Enrich overall analytics on first leg
	// The customer buying YES pays (100 - noBid), so that's the "quoted parlay price".
	if len(enrichedLegs) > 0 {
		enrichedLegs[0].OverallFair = fmt.Sprintf("%.2f%%", marketPriceCents)
		enrichedLegs[0].OverallEdge = fmt.Sprintf("%+.2f%%", edgeCents)
		enrichedLegs[0].QuotedProb = fmt.Sprintf("%.2f%%", float64(customerYesCost))
	}

	return yesBidDollars, noBidDollars, enrichedLegs, nil
}

// probToAmericanOdds converts a 0-1 probability to American odds format
func probToAmericanOdds(p float64) string {
	if p <= 0 || p >= 1 {
		return "N/A"
	}
	if p > 0.5 {
		odds := -100.0 * p / (1.0 - p)
		return fmt.Sprintf("%d", int(math.Round(odds)))
	} else {
		odds := 100.0 * (1.0 - p) / p
		return fmt.Sprintf("+%d", int(math.Round(odds)))
	}
}

// calculateVig determines the margin to deduct based on leg count.
// Now uses the injected VigProvider for dynamic reloading.
func (e *marketEngine) calculateVig(ctx context.Context, legCount int) int {
	return e.vig.GetVig(ctx, legCount)
}
