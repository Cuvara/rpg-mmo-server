package moderation

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// Stream scopes and event kinds of the Nakama moderation feed
// (backend/nakama/moderation/records.go). The gateway acts on KindBan and
// KindKick only; KindMute and KindLift are decoded and ignored.
const (
	ScopeGame    = "game"
	ScopeAccount = "account"

	KindBan  = "ban"
	KindKick = "kick"
	KindMute = "mute"
	KindLift = "lift"
)

// RPC ids (backend/nakama/moderation/rpc_common.go). Both are server-only and
// reachable with the runtime HTTP key.
const (
	RPCCheck  = "moderation_check"
	RPCEvents = "moderation_events"
)

// Page limits of moderation_events: 0 asks for the default, and Nakama refuses
// a limit above MaxEventsLimit.
const (
	DefaultEventsLimit = 100
	MaxEventsLimit     = 500
)

// DefaultClientTimeout bounds one HTTP call when NewClient gets no timeout. The
// MsgAuth check uses a shorter per-call context deadline on top of it.
const DefaultClientTimeout = 2 * time.Second

// maxReplyBytes caps a reply body. A full events page (500 events) is well
// under 200 KiB.
const maxReplyBytes = 4 << 20

// Status mirrors the moderation_check reply. The gateway decides on Banned
// only, which is true when either the game record or the account record holds
// an active ban.
type Status struct {
	Banned          bool  `json:"banned"`
	GameBanned      bool  `json:"game_banned"`
	AccountBanned   bool  `json:"account_banned"`
	Muted           bool  `json:"muted"`
	BanUntil        int64 `json:"ban_until"`
	GameBanUntil    int64 `json:"game_ban_until"`
	AccountBanUntil int64 `json:"account_ban_until"`
	MuteUntil       int64 `json:"mute_until"`
}

// Event mirrors one entry of the moderation feed. Seq is the action time in
// Unix nanoseconds and the prefix of EventID; both order the feed.
type Event struct {
	Seq       int64  `json:"seq"`
	EventID   string `json:"event_id"`
	Kind      string `json:"kind"`
	UserID    string `json:"user_id"`
	Scope     string `json:"scope"`
	Until     int64  `json:"until"`
	What      string `json:"what,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// EventsPage is one moderation_events reply. With an empty request cursor it
// holds no events and Cursor is the newest settled event id (empty when the
// feed is empty). With a cursor it holds the events after it, ascending, and
// Cursor is the last event id or the request cursor when there was none.
type EventsPage struct {
	Events []Event `json:"events"`
	Cursor string  `json:"cursor"`
}

// RPCError is a non-2xx reply from Nakama. Code and Message come from the
// gRPC-gateway error body when it decodes.
type RPCError struct {
	RPC     string
	Status  int
	Code    int
	Message string
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("moderation: %s status %d (code %d): %s", e.RPC, e.Status, e.Code, e.Message)
}

// Client calls the moderation RPCs on Nakama over the server-to-server HTTP
// key. It is safe for concurrent use.
type Client struct {
	baseURL string
	httpKey string
	client  *http.Client
}

// NewClient builds a moderation client.
//
// pinPath follows transfer.NewNakamaPartyTLS: an https base URL requires the PEM
// of the certificate Nakama presents (self-signed by design, ADR-24 decision
// 4), and a pin on a plaintext URL is an error. The pin goes into RootCAs, so
// the host name is still verified; InsecureSkipVerify is never used.
func NewClient(baseURL, httpKey, pinPath string, timeout time.Duration) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, errors.New("moderation client: NAKAMA_URL is empty")
	}
	if httpKey == "" {
		return nil, errors.New("moderation client: NAKAMA_HTTP_KEY is empty")
	}
	if timeout <= 0 {
		timeout = DefaultClientTimeout
	}
	client := &http.Client{Timeout: timeout}

	isHTTPS := strings.HasPrefix(base, "https://")
	if pinPath != "" && !isHTTPS {
		return nil, fmt.Errorf(
			"moderation client: NAKAMA_TLS_PIN is set but NAKAMA_URL is not https (%s): a pin on a "+
				"plaintext hop protects nothing while reading as though it does", base)
	}
	if isHTTPS {
		if pinPath == "" {
			return nil, fmt.Errorf(
				"moderation client: NAKAMA_URL is https (%s) but NAKAMA_TLS_PIN is empty; Nakama's "+
					"meta-hop certificate is self-signed by design (ADR-24 decision 4) "+
					"and must be pinned, never trusted through a CA", base)
		}
		pem, err := os.ReadFile(pinPath)
		if err != nil {
			return nil, fmt.Errorf("moderation client: read NAKAMA_TLS_PIN %s: %w", pinPath, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("moderation client: NAKAMA_TLS_PIN %s is not a PEM certificate", pinPath)
		}
		client.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		}
	}
	return &Client{baseURL: base, httpKey: httpKey, client: client}, nil
}

type checkRequest struct {
	UserID string `json:"user_id"`
	GameID string `json:"game_id"`
}

type eventsRequest struct {
	Scope  string `json:"scope"`
	GameID string `json:"game_id"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}

// Check returns the moderation status of userID in game (empty game means the
// default game, ADR-33). A non-nil error means Nakama gave no answer: the
// caller's fail policy decides what that means for the login.
func (c *Client) Check(ctx context.Context, game, userID string) (Status, error) {
	if userID == "" {
		return Status{}, errors.New("moderation: check: empty user id")
	}
	var status Status
	req := checkRequest{UserID: userID, GameID: constants.GameOrDefault(game)}
	if err := c.call(ctx, RPCCheck, req, &status); err != nil {
		return Status{}, err
	}
	return status, nil
}

// Banned reports whether userID is banned in game, by the game record or the
// account record. It satisfies server.ModerationChecker.
func (c *Client) Banned(ctx context.Context, game, userID string) (bool, error) {
	status, err := c.Check(ctx, game, userID)
	if err != nil {
		return false, err
	}
	return status.Banned, nil
}

// Events reads one page of the moderation feed. scope is ScopeGame or
// ScopeAccount; the account feed is stack level, and game only selects the
// Nakama game context of the call. limit 0 asks for DefaultEventsLimit.
func (c *Client) Events(ctx context.Context, scope, game, cursor string, limit int) (EventsPage, error) {
	if scope != ScopeGame && scope != ScopeAccount {
		return EventsPage{}, fmt.Errorf("moderation: events: unknown scope %q", scope)
	}
	if limit < 0 || limit > MaxEventsLimit {
		return EventsPage{}, fmt.Errorf("moderation: events: limit %d outside 0..%d", limit, MaxEventsLimit)
	}
	var page EventsPage
	req := eventsRequest{Scope: scope, GameID: constants.GameOrDefault(game), Cursor: cursor, Limit: limit}
	if err := c.call(ctx, RPCEvents, req, &page); err != nil {
		return EventsPage{}, err
	}
	if page.Events == nil {
		page.Events = []Event{}
	}
	return page, nil
}

// call posts one RPC. Nakama's RPC payload is a JSON string that contains the
// JSON document, so the request body is double encoded and the reply is
// {"payload":"<json>"}; this is the upstream API shape, as in party_get.
func (c *Client) call(ctx context.Context, rpc string, in, out any) error {
	if c == nil || c.baseURL == "" {
		return errors.New("moderation: no Nakama URL configured")
	}
	inner, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("moderation: %s: marshal payload: %w", rpc, err)
	}
	body, err := json.Marshal(string(inner))
	if err != nil {
		return fmt.Errorf("moderation: %s: wrap payload: %w", rpc, err)
	}

	endpoint := fmt.Sprintf("%s/v2/rpc/%s?http_key=%s", c.baseURL, rpc, url.QueryEscape(c.httpKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("moderation: %s: build request: %s", rpc, c.redact(err.Error()))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("moderation: call %s: %w", rpc, c.redactError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var errBody struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&errBody)
		return &RPCError{RPC: rpc, Status: resp.StatusCode, Code: errBody.Code, Message: errBody.Message}
	}

	var envelope struct {
		Payload string `json:"payload"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReplyBytes)).Decode(&envelope); err != nil {
		return fmt.Errorf("moderation: %s: decode envelope: %w", rpc, err)
	}
	if envelope.Payload == "" {
		return fmt.Errorf("moderation: %s: empty payload", rpc)
	}
	if err := json.Unmarshal([]byte(envelope.Payload), out); err != nil {
		return fmt.Errorf("moderation: %s: decode payload: %w", rpc, err)
	}
	return nil
}

// redactError keeps the HTTP key out of an error. net/http wraps a transport
// failure in *url.Error whose text holds the full URL, query string included;
// the URL is replaced with one whose key is masked, and the chain is kept so
// errors.Is(err, context.DeadlineExceeded) still works.
func (c *Client) redactError(err error) error {
	if uerr, ok := errors.AsType[*url.Error](err); ok {
		uerr.URL = c.redact(uerr.URL)
		return uerr
	}
	if text := err.Error(); c.redact(text) != text {
		return errors.New(c.redact(text))
	}
	return err
}

func (c *Client) redact(s string) string {
	if c.httpKey == "" {
		return s
	}
	s = strings.ReplaceAll(s, url.QueryEscape(c.httpKey), "REDACTED")
	return strings.ReplaceAll(s, c.httpKey, "REDACTED")
}
