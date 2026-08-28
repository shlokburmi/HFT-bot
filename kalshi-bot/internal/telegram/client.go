package telegram

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Client handles sending messages to Telegram.
type Client struct {
	token        string
	chatID       string
	quotesChatID string
	client       *http.Client

	mu       sync.Mutex
	lastSend map[string]time.Time
}

const minSendInterval = 1500 * time.Millisecond

// NewClient creates a new Telegram client. If token or chatID are empty,
// the client acts as a safe no-op.
func NewClient(token, chatID, quotesChatID string) *Client {
	return &Client{
		token:        token,
		chatID:       chatID,
		quotesChatID: quotesChatID,
		client: &http.Client{
			Timeout: 15 * time.Second,
		},
		lastSend: make(map[string]time.Time),
	}
}

// SendMessage asynchronously sends a text message to the configured main chat.
func (c *Client) SendMessage(log *slog.Logger, text string) {
	if c.token == "" || c.chatID == "" {
		return
	}
	c.sendMessage(log, c.chatID, text)
}

// SendQuotesMessage asynchronously sends a detailed text message to the configured quotes chat.
func (c *Client) SendQuotesMessage(log *slog.Logger, text string) {
	if c.token == "" || c.quotesChatID == "" {
		return
	}
	c.sendMessage(log, c.quotesChatID, text)
}

func (c *Client) waitTurn(chatID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if last, ok := c.lastSend[chatID]; ok {
		if wait := minSendInterval - time.Since(last); wait > 0 {
			time.Sleep(wait)
		}
	}
	c.lastSend[chatID] = time.Now()
}

func (c *Client) sendMessage(log *slog.Logger, targetChatID string, text string) {
	go func() {
		c.waitTurn(targetChatID)

		url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", c.token)
		payload := map[string]interface{}{
			"chat_id":    targetChatID,
			"text":       text,
			"parse_mode": "HTML",
		}

		body, err := json.Marshal(payload)
		if err != nil {
			log.Error("telegram: failed to marshal payload", "err", err)
			return
		}

		for attempt := 0; attempt < 3; attempt++ {
			req, err := http.NewRequest("POST", url, bytes.NewBuffer(body))
			if err != nil {
				log.Error("telegram: failed to create request", "err", err)
				return
			}
			req.Header.Set("Content-Type", "application/json")

			resp, err := c.client.Do(req)
			if err != nil {
				log.Error("telegram: request failed", "err", err, "chat_id", targetChatID)
				return
			}

			if resp.StatusCode == 429 {
				retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
				resp.Body.Close()
				log.Warn("telegram: rate limited — retrying", "chat_id", targetChatID, "retry_after_s", retryAfter)
				time.Sleep(time.Duration(retryAfter) * time.Second)
				continue
			}

			if resp.StatusCode >= 400 {
				respBody, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				log.Error("telegram: API returned error", "status", resp.StatusCode, "chat_id", targetChatID, "body", string(respBody))
				return
			}
			resp.Body.Close()
			return
		}
		log.Error("telegram: gave up after rate-limit retries", "chat_id", targetChatID)
	}()
}

func parseRetryAfter(header string) int {
	if header == "" {
		return 3
	}
	if n, err := strconv.Atoi(header); err == nil && n > 0 {
		return n
	}
	return 3
}
