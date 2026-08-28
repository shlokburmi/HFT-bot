package pricing

import (
	"testing"
)

func TestDetectCorrelation(t *testing.T) {
	tests := []struct {
		name          string
		legs          []MVELeg
		expectedType  CorrelationType
		shouldDecline bool
	}{
		{
			name: "Same Player - Two NBA legs same player",
			legs: []MVELeg{
				{EventTicker: "KXNBA-25OCT24-LALMIN", MarketTicker: "KXNBA-25OCT24-LALMIN-LEBRON_JAMES-PTS"},
				{EventTicker: "KXNBA-25OCT24-LALMIN", MarketTicker: "KXNBA-25OCT24-LALMIN-LEBRON_JAMES-REB"},
			},
			expectedType:  SamePlayer,
			shouldDecline: false,
		},
		{
			name: "Stack - 3+ legs same player",
			legs: []MVELeg{
				{EventTicker: "KXNBA-25OCT24-LALMIN", MarketTicker: "KXNBA-25OCT24-LALMIN-LEBRON_JAMES-PTS"},
				{EventTicker: "KXNBA-25OCT24-LALMIN", MarketTicker: "KXNBA-25OCT24-LALMIN-LEBRON_JAMES-REB"},
				{EventTicker: "KXNBA-25OCT24-LALMIN", MarketTicker: "KXNBA-25OCT24-LALMIN-LEBRON_JAMES-AST"},
			},
			expectedType:  Stack,
			shouldDecline: true, // Refuse due to extreme correlation
		},
		{
			name: "Same Game - LeBron and Curry opposing teams",
			legs: []MVELeg{
				{EventTicker: "KXNBA-25OCT24-LALGSW", MarketTicker: "KXNBA-25OCT24-LALGSW-LEBRON_JAMES-PTS"},
				{EventTicker: "KXNBA-25OCT24-LALGSW", MarketTicker: "KXNBA-25OCT24-LALGSW-STEPHEN_CURRY-3PM"},
			},
			expectedType:  SameGame,
			shouldDecline: false,
		},
		{
			name: "Independent - Different games",
			legs: []MVELeg{
				{EventTicker: "KXNBA-25OCT24-LALGSW", MarketTicker: "KXNBA-25OCT24-LALGSW-LEBRON_JAMES-PTS"},
				{EventTicker: "KXNBA-26OCT24-PHXDAL", MarketTicker: "KXNBA-26OCT24-PHXDAL-KEVIN_DURANT-PTS"},
			},
			expectedType:  None,
			shouldDecline: false,
		},
		{
			name: "Same Game - Unknown Teams (World Cup Soccer)",
			legs: []MVELeg{
				{EventTicker: "KXWCGAME-26JUN18-ARGFRA", MarketTicker: "KXWCGAME-26JUN18-ARGFRA-ARG"},
				{EventTicker: "KXWCSPREAD-26JUN18-ARGFRA", MarketTicker: "KXWCSPREAD-26JUN18-ARGFRA-FRA"},
			},
			expectedType:  SameGame,
			shouldDecline: false,
		},
		{
			name: "Independent - Unknown Teams (World Cup Soccer different games)",
			legs: []MVELeg{
				{EventTicker: "KXWCGAME-26JUN18-ARGFRA", MarketTicker: "KXWCGAME-26JUN18-ARGFRA-ARG"},
				{EventTicker: "KXWCGAME-26JUN18-CANQAT", MarketTicker: "KXWCGAME-26JUN18-CANQAT-CAN"},
			},
			expectedType:  None,
			shouldDecline: false,
		},
		{
			name: "Player Team - Same Game (Moneyline + Player Prop)",
			legs: []MVELeg{
				{EventTicker: "KXNBA-25OCT24-LALMIN", MarketTicker: "KXNBA-25OCT24-LALMIN-ML"},
				{EventTicker: "KXNBA-25OCT24-LALMIN-LEBRON_JAMES-PTS", MarketTicker: "KXNBA-25OCT24-LALMIN-LEBRON_JAMES-PTS"},
			},
			expectedType:  PlayerTeam,
			shouldDecline: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := DetectCorrelation(tt.legs)
			if result.Type != tt.expectedType {
				t.Errorf("Expected Type %v, got %v", tt.expectedType, result.Type)
			}
			if result.ShouldDecline != tt.shouldDecline {
				t.Errorf("Expected ShouldDecline %v, got %v", tt.shouldDecline, result.ShouldDecline)
			}
		})
	}
}
