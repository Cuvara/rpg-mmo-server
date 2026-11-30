package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/runtime"
)

// CatalogSource supplies the current catalog and version. InitModule sets this
// to catalog.Load before serving calls; the default preserves pre-publish gold.
// Configure it only during initialisation, never while RPCs are running.
var CatalogSource = func(ctx context.Context, nk econ.NK, game string) (econ.CatalogDocument, error) {
	return econ.CatalogDocument{Catalog: econ.DefaultCatalog()}, nil
}

// ApplyRPC is economy_apply, callable only through runtime.http_key.
func ApplyRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return applyCore(ctx, logger, nk, payload, time.Now)
}

func applyCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.ApplyRequest
	if !strings.HasPrefix(strings.TrimSpace(payload), "{") || json.Unmarshal([]byte(payload), &req) != nil {
		return "", econ.ErrInvalidPayload
	}
	// Version zero is meaningful, so distinguish an explicit 0 from omission.
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(payload), &fields) != nil {
		return "", econ.ErrInvalidPayload
	}
	if value, exists := fields["catalog_version"]; !exists || string(value) == "null" {
		return "", invalidField("catalog_version")
	}
	in := ApplyInput{UserID: req.UserID, OperationID: req.OperationID, Reason: req.Reason,
		CatalogVersion: req.CatalogVersion, Entries: req.Entries, Source: req.Source, Now: now().Unix()}
	if err := validateInput(in); err != nil {
		return "", err
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	document, err := CatalogSource(ctx, nk, game)
	if err != nil {
		logger.Error("load economy_apply catalog: %v", err)
		return "", econ.ErrInternal
	}
	in.Catalog, in.CatalogVersionApplied = document.Catalog, document.Version
	response, err := Apply(ctx, nk, game, in)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(response)
	if err != nil {
		return "", econ.ErrInternal
	}
	return string(out), nil
}
