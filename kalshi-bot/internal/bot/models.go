package bot

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"rfqbot/internal/pricing"
)

// FlexFloat handles parsing float values that can be either JSON numbers or JSON strings.
type FlexFloat float64

func (ff *FlexFloat) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			*ff = 0
			return nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		*ff = FlexFloat(f)
		return nil
	}
	var f float64
	if err := json.Unmarshal(b, &f); err == nil {
		*ff = FlexFloat(f)
		return nil
	}
	return fmt.Errorf("failed to unmarshal FlexFloat from %s", string(b))
}

// WSEvent is the outer envelope for all WebSocket messages
type WSEvent struct {
	Type string          `json:"type"`
	Msg  json.RawMessage `json:"msg"`
}

// RFQMsg is the typed struct for rfq_created messages
type RFQMsg struct {
	ID                  string   `json:"id"`
	MarketTicker        string   `json:"market_ticker"`
	EventTicker         string   `json:"event_ticker"`
	TargetCostDollars   string   `json:"target_cost_dollars"`
	ContractsFP         string           `json:"contracts_fp"`
	Contracts           int64            `json:"contracts"`
	MVECollectionTicker string           `json:"mve_collection_ticker"`
	CreatorID           string           `json:"creator_id"`
	MVESelectedLegs     []pricing.MVELeg `json:"mve_selected_legs"`
	IsHVM               bool             `json:"is_hvm"`
}

// QuoteAcceptedMsg is the typed struct for quote_accepted messages
type QuoteAcceptedMsg struct {
	QuoteID              string    `json:"quote_id"`
	RFQID                string    `json:"rfq_id"`
	AcceptedSide         string    `json:"accepted_side"`
	ContractsAcceptedFP  FlexFloat `json:"contracts_accepted_fp"`
	YesContractsFP       FlexFloat `json:"yes_contracts_fp"`
	NoContractsFP        FlexFloat `json:"no_contracts_fp"`
	YesContractsOfferedFP FlexFloat `json:"yes_contracts_offered_fp"`
	NoContractsOfferedFP  FlexFloat `json:"no_contracts_offered_fp"`
	YesBidDollars        FlexFloat `json:"yes_bid_dollars"`
	NoBidDollars         FlexFloat `json:"no_bid_dollars"`
	RFQTargetCostDollars FlexFloat `json:"rfq_target_cost_dollars"`
	MarketTicker         string    `json:"market_ticker"`
	IsHVM                bool      `json:"is_hvm"`
}

// MarketSettledMsg is the typed struct for market settlement events
type MarketSettledMsg struct {
	MarketTicker string `json:"market_ticker"`
	Status       string `json:"status"`
}
