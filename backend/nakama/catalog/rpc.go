package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/heroiclabs/nakama-common/runtime"
)

var catalogGetLimiter = ratelimit.NewLimiter(econ.CatalogGetRatePerSec, econ.CatalogGetBurst, econ.RateLimitIdleTTL)

func init() {
	catalogGetLimiter.StartCleanup(time.Minute)
}

// PublishRPC implements the server-only admin_catalog_publish RPC.
func PublishRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return catalogPublishCore(ctx, logger, nk, payload, time.Now)
}

func catalogPublishCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.CatalogPublishRequest
	if !isObject(payload) || json.Unmarshal([]byte(payload), &req) != nil {
		return "", econ.ErrInvalidPayload
	}
	if strings.TrimSpace(req.Actor) == "" || len(req.Actor) > econ.MaxActorLen {
		return "", econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, "actor")
	}
	if strings.TrimSpace(req.Reason) == "" || len(req.Reason) > econ.MaxReasonLen {
		return "", econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, "reason")
	}
	// Preserve presence information for the optional string field, which the
	// fixed econ.Item type cannot express (absent and empty share a Go value).
	var shape struct {
		ExpectedVersion *int64 `json:"expected_version"`
		Catalog         struct {
			Items []map[string]json.RawMessage `json:"items"`
		} `json:"catalog"`
	}
	if json.Unmarshal([]byte(payload), &shape) != nil {
		return "", econ.ErrInvalidPayload
	}
	if shape.ExpectedVersion == nil {
		return "", econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, "expected_version")
	}
	var presenceFailures refusals
	for i, item := range shape.Catalog.Items {
		if raw, exists := item["visual_key"]; exists {
			var key string
			if json.Unmarshal(raw, &key) != nil || key == "" {
				presenceFailures.add(econ.ReasonInvalidVisualKey, "items."+req.Catalog.Items[i].ID+".visual_key")
			}
		}
	}
	if len(presenceFailures) != 0 {
		// Combine presence-only errors with the typed catalog's other errors.
		// Validate cannot distinguish an omitted visual_key from an empty one.
		if err := Validate(req.Catalog); err != nil {
			for _, message := range strings.Split(err.Error(), "; ") {
				if len(presenceFailures) < econ.MaxValidationErrors {
					presenceFailures = append(presenceFailures, message)
				}
			}
		}
		return "", presenceFailures.err(econ.CodeInvalidArgument)
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	response, err := Publish(ctx, nk, game, req, now)
	if err != nil {
		if err == econ.ErrInternal {
			logger.Error("catalog publish storage failure for game %s", game)
		}
		return "", err
	}
	return marshalResponse(response)
}

// GetRPC implements catalog_get for session and server callers.
func GetRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return catalogGetCore(ctx, logger, nk, payload, time.Now)
}

func catalogGetCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	userID := econ.SessionUserID(ctx)
	if userID != "" && !catalogGetLimiter.AllowAt(userID, now()) {
		return "", econ.ErrRateLimited
	}
	var req econ.CatalogGetRequest
	if strings.TrimSpace(payload) != "" && (!isObject(payload) || json.Unmarshal([]byte(payload), &req) != nil) {
		return "", econ.ErrInvalidPayload
	}
	if req.Version < 0 {
		return "", econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, "version")
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	key := econ.CatalogCurrentKey
	if req.Version != 0 {
		key = econ.CatalogVersionKey(req.Version)
	}
	document, _, err := read(ctx, nk, game, key)
	if err != nil {
		logger.Error("catalog read failed for game %s: %v", game, err)
		return "", econ.ErrInternal
	}
	if document.Version == 0 {
		if req.Version != 0 {
			return "", econ.Refuse(econ.CodeNotFound, econ.ReasonUnknownVersion, strconv.FormatInt(req.Version, 10))
		}
		return marshalResponse(econ.CatalogGetResponse{})
	}
	response := econ.CatalogGetResponse{Version: document.Version, Hash: document.Hash, Published: true}
	if req.Version == 0 && req.IfHash == document.Hash {
		response.NotModified = true
		return marshalResponse(response)
	}
	response.PublishedAt = document.PublishedAt
	response.Catalog = &document.Catalog
	if userID == "" {
		return marshalResponse(response)
	}
	// Catalog.LootTables has no omitempty tag in the fixed contract types.
	// Remove the JSON field entirely from the session response, rather than
	// returning null, while retaining the stored hash as the version token.
	data, err := json.Marshal(response)
	if err != nil {
		return "", econ.ErrInternal
	}
	var clientResponse map[string]json.RawMessage
	var clientCatalog map[string]json.RawMessage
	if json.Unmarshal(data, &clientResponse) != nil || json.Unmarshal(clientResponse["catalog"], &clientCatalog) != nil {
		return "", econ.ErrInternal
	}
	delete(clientCatalog, "loot_tables")
	clientResponse["catalog"], err = json.Marshal(clientCatalog)
	if err != nil {
		return "", econ.ErrInternal
	}
	return marshalResponse(clientResponse)
}

func isObject(payload string) bool {
	s := strings.TrimSpace(payload)
	return len(s) >= 2 && s[0] == '{' && s[len(s)-1] == '}'
}

func marshalResponse(response interface{}) (string, error) {
	data, err := json.Marshal(response)
	if err != nil {
		return "", econ.ErrInternal
	}
	return string(data), nil
}
