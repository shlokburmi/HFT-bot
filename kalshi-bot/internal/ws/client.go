package ws

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"rfqbot/internal/auth"
)

// Handler receives raw JSON frames from the communications channel.
type Handler func(ctx context.Context, payload []byte)

// RunDialLoop connects with Kalshi auth headers, subscribes to communications, and processes messages until ctx done.
// dynamicSub is an optional channel to send additional tickers to subscribe to mid-connection.
func RunDialLoop(ctx context.Context, log *slog.Logger, wsURL string, signer *auth.Signer, onMessage Handler, channels []string, getParams func() map[string]any, shardFactor, shardKey int, dynamicSub <-chan []string) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := oneConnection(ctx, log, wsURL, signer, onMessage, channels, getParams, shardFactor, shardKey, dynamicSub)
		if ctx.Err() != nil {
			return
		}
		// Add randomized jitter between 0 and 500ms to prevent thundering herd on reconnect
		jitter := time.Duration(rand.Intn(500)) * time.Millisecond
		sleepDuration := backoff + jitter
		log.Warn("websocket disconnected", "err", err, "reconnect_in", sleepDuration)
		select {
		case <-ctx.Done():
			return
		case <-time.After(sleepDuration):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

var cmdID atomic.Uint32

func oneConnection(ctx context.Context, log *slog.Logger, wsURL string, signer *auth.Signer, onMessage Handler, channels []string, getParams func() map[string]any, shardFactor, shardKey int, dynamicSub <-chan []string) error {
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	sig, err := signer.SignWebSocket(ts)
	if err != nil {
		return err
	}
	header := http.Header{}
	header.Set("KALSHI-ACCESS-KEY", signer.KeyID())
	header.Set("KALSHI-ACCESS-SIGNATURE", sig)
	header.Set("KALSHI-ACCESS-TIMESTAMP", ts)

	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL, header)
	if err != nil {
		return err
	}
	defer conn.Close()

	// Drain any pending dynamic subscription requests from a previous connection session
	if dynamicSub != nil {
	drainLoop:
		for {
			select {
			case <-dynamicSub:
			default:
				break drainLoop
			}
		}
	}

	conn.SetReadDeadline(time.Now().Add(120 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(120 * time.Second))
		return nil
	})

	subID := cmdID.Add(1)
	subParams := map[string]any{
		"channels": channels,
	}
	var extraParams map[string]any
	if getParams != nil {
		extraParams = getParams()
	}
	for k, v := range extraParams {
		subParams[k] = v
	}
	sub := map[string]any{
		"id":     subID,
		"cmd":    "subscribe",
		"params": subParams,
	}
	if shardFactor > 0 {
		subParams["shard_factor"] = shardFactor
		subParams["shard_key"] = shardKey
	}
	if err := conn.WriteJSON(sub); err != nil {
		return err
	}
	log.Info("subscribed", "channels", channels, "cmd_id", subID)

	readErr := make(chan error, 1)
	go func() {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				readErr <- err
				return
			}
			// Check for fatal Kalshi WebSocket errors (e.g. Command Timeout, code 18)
			var errEnv struct {
				Type string `json:"type"`
				Msg  struct {
					Code int    `json:"code"`
					Msg  string `json:"msg"`
				} `json:"msg"`
			}
			if json.Unmarshal(data, &errEnv) == nil && errEnv.Type == "error" && errEnv.Msg.Code == 18 {
				readErr <- fmt.Errorf("fatal ws command timeout: %s (code 18)", errEnv.Msg.Msg)
				return
			}
			onMessage(ctx, data)
		}
	}()

	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			return ctx.Err()
		case err := <-readErr:
			return err
		case newTickers := <-dynamicSub:
			if len(newTickers) == 0 {
				continue
			}
			subID := cmdID.Add(1)
			sub := map[string]any{
				"id":  subID,
				"cmd": "subscribe",
				"params": map[string]any{
					"channels":       channels,
					"market_tickers": newTickers,
				},
			}
			if err := conn.WriteJSON(sub); err != nil {
				return err
			}
			log.Debug("dynamic subscription added", "tickers", newTickers, "cmd_id", subID)
		case <-tick.C:
			deadline := time.Now().Add(5 * time.Second)
			if err := conn.WriteControl(websocket.PingMessage, []byte("ping"), deadline); err != nil {
				return err
			}
		}
	}
}
