package pricing

import (
	"fmt"
	"rfqbot/internal/ticker"
	"strings"
)

type CorrelationType int

const (
	None CorrelationType = iota
	SamePlayer
	SameTeam
	PlayerTeam
	SameGame
	Stack
)

// CorrelationResult matches 1.md logic exactly
type CorrelationResult struct {
	Type          CorrelationType
	VigMultiplier float64
	ShouldDecline bool
	Reason        string
}

// DetectCorrelation checks an array of RFQ legs and returns the exact CorrelationResult specified in 1.md
func DetectCorrelation(legs []MVELeg) CorrelationResult {
	if len(legs) <= 1 {
		return CorrelationResult{Type: None, VigMultiplier: 1.0, ShouldDecline: false, Reason: "Independent"}
	}

	// 1. Group legs by entity (Player/Team)
	entityGroups := make(map[string][]ticker.Info)
	dateGroups := make(map[string][]ticker.Info)

	for _, leg := range legs {
		t := ticker.Parse(leg.MarketTicker)
		key := fmt.Sprintf("%s:%s", t.Date, t.Entity)
		entityGroups[key] = append(entityGroups[key], t)
		dateGroups[t.Date] = append(dateGroups[t.Date], t)
	}

	// 2. Check STACK: 3+ legs same player/team
	for key, lgs := range entityGroups {
		if len(lgs) >= 3 {
			return CorrelationResult{
				Type:          Stack,
				VigMultiplier: 3.0,
				ShouldDecline: true,
				Reason:        fmt.Sprintf("3+ legs same entity: %s", key),
			}
		}
	}

	// 3. Check SAME_PLAYER: 2 legs same player
	for _, lgs := range entityGroups {
		if len(lgs) == 2 && !lgs[0].IsTeam && strings.Contains(lgs[0].Entity, "_") {
			return CorrelationResult{
				Type:          SamePlayer,
				VigMultiplier: 1.8,
				ShouldDecline: false,
				Reason:        fmt.Sprintf("2 legs same player: %s", lgs[0].Entity),
			}
		}
	}

	// 4. Check SAME_GAME: Multiple legs from same matchup
	matchupGroups := make(map[string][]MVELeg)
	for _, leg := range legs {
		token := getMatchupToken(leg)
		matchupGroups[token] = append(matchupGroups[token], leg)
	}

	for matchup, mlegs := range matchupGroups {
		if len(mlegs) >= 2 {
			hasML := false
			hasProp := false
			for _, l := range mlegs {
				t := ticker.Parse(l.MarketTicker)
				if t.IsMoneyline {
					hasML = true
				} else {
					hasProp = true
				}
			}

			if hasML && hasProp {
				return CorrelationResult{
					Type:          PlayerTeam,
					VigMultiplier: 2.0,
					ShouldDecline: false,
					Reason:        fmt.Sprintf("ML + player prop same game: %s", matchup),
				}
			} else {
				return CorrelationResult{
					Type:          SameGame,
					VigMultiplier: 1.5,
					ShouldDecline: false,
					Reason:        fmt.Sprintf("Multiple legs same game: %s", matchup),
				}
			}
		}
	}

	return CorrelationResult{Type: None, VigMultiplier: 1.0, ShouldDecline: false, Reason: "Independent"}
}

func getMatchupToken(leg MVELeg) string {
	// 1. Try to extract from EventTicker first (e.g. KXNBA-25OCT24-LALMIN)
	if leg.EventTicker != "" {
		parts := strings.Split(leg.EventTicker, "-")
		if len(parts) >= 3 {
			// The third part is the matchup/game token (e.g., LALMIN)
			return parts[2]
		}
	}

	// 2. Try to extract from MarketTicker (e.g. KXNBA-25OCT24-LALMIN-ML)
	parts := strings.Split(leg.MarketTicker, "-")
	if len(parts) >= 3 {
		// Usually: KXNBA-25OCT24-LALMIN-LEBRON_JAMES-PTS
		// Let's verify parts[2] is a matchup token and not a player name (player names contain underscores)
		if !strings.Contains(parts[2], "_") {
			return parts[2]
		}
	}

	// 3. Fallback to a completely unique key for each market ticker to treat them as independent
	return "INDIVIDUAL_" + leg.MarketTicker
}
