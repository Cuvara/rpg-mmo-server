package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Report states.
const (
	ReportOpen     = "open"
	ReportResolved = "resolved"
)

// Bounds of the report RPCs (bytes).
const (
	MaxReportReasonLen     = 64
	MaxReportNoteLen       = 500
	MaxReportRefLen        = 128
	MaxReportResolutionLen = 64
)

type banRequest struct {
	GameID          string `json:"game_id"`
	UserID          string `json:"user_id"`
	Actor           string `json:"actor"`
	Reason          string `json:"reason"`
	DurationSeconds int64  `json:"duration_seconds"`
	Permanent       bool   `json:"permanent"`
	Scope           string `json:"scope"`
}

type okResponse struct {
	OK bool `json:"ok"`
}

func banRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
	var req banRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	scope, err := scopeOrDefault(req.Scope)
	if err != nil {
		return "", err
	}
	until, err := durationUntil(req.DurationSeconds, req.Permanent)
	if err != nil {
		return "", err
	}
	if err := Ban(ctx, store, game, req.UserID, req.Actor, req.Reason, until, scope); err != nil {
		return "", err
	}
	return encode(struct {
		OK    bool   `json:"ok"`
		Until int64  `json:"until"`
		Scope string `json:"scope"`
	}{true, until, scope})
}

type muteRequest struct {
	GameID          string `json:"game_id"`
	UserID          string `json:"user_id"`
	Actor           string `json:"actor"`
	Reason          string `json:"reason"`
	DurationSeconds int64  `json:"duration_seconds"`
	Permanent       bool   `json:"permanent"`
}

func muteRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
	var req muteRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	until, err := durationUntil(req.DurationSeconds, req.Permanent)
	if err != nil {
		return "", err
	}
	if err := Mute(ctx, store, game, req.UserID, req.Actor, req.Reason, until); err != nil {
		return "", err
	}
	return encode(struct {
		OK    bool  `json:"ok"`
		Until int64 `json:"until"`
	}{true, until})
}

type liftRequest struct {
	GameID string `json:"game_id"`
	UserID string `json:"user_id"`
	Actor  string `json:"actor"`
	Reason string `json:"reason"`
	Scope  string `json:"scope"`
	What   string `json:"what"`
}

func liftRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
	var req liftRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	scope, err := scopeOrDefault(req.Scope)
	if err != nil {
		return "", err
	}
	lifted, err := Lift(ctx, store, game, req.UserID, req.Actor, req.Reason, scope, req.What)
	if err != nil {
		return "", err
	}
	return encode(struct {
		OK     bool `json:"ok"`
		Lifted bool `json:"lifted"`
	}{true, lifted})
}

type kickRequest struct {
	GameID string `json:"game_id"`
	UserID string `json:"user_id"`
	Actor  string `json:"actor"`
	Reason string `json:"reason"`
	Scope  string `json:"scope"`
}

func kickRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
	var req kickRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	scope, err := scopeOrDefault(req.Scope)
	if err != nil {
		return "", err
	}
	if err := Kick(ctx, store, game, req.UserID, req.Actor, req.Reason, scope); err != nil {
		return "", err
	}
	return encode(okResponse{true})
}

type userRequest struct {
	GameID string `json:"game_id"`
	UserID string `json:"user_id"`
}

// statusFor lazily lifts an expired account ban, then reads both scopes. A lift
// that fails is logged and ignored: the timer already says the ban is over, and
// the next sweep retries the native unban. A read failure fails closed.
func statusFor(ctx context.Context, logger runtime.Logger, store Store, game, userID string) (Records, Status, error) {
	if strings.TrimSpace(userID) == "" {
		return Records{}, Status{}, invalidArgument("user_id")
	}
	if _, err := LiftIfExpired(ctx, store, userID); err != nil && !errors.Is(err, ErrAborted) {
		logger.Warn("moderation: lazy lift of expired account ban for user %s failed: %v", userID, err)
	}
	recs, err := LoadRecords(ctx, store, game, userID)
	if err != nil {
		return Records{}, Status{}, err
	}
	return recs, recs.status(now()), nil
}

// moderation_check answers with the Status JSON (both scopes).
func checkRPC(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error) {
	var req userRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	_, status, err := statusFor(ctx, logger, store, game, req.UserID)
	if err != nil {
		return "", err
	}
	return encode(status)
}

type getResponse struct {
	Status
	GameRecord    *GameRecord    `json:"game_record"`
	AccountRecord *AccountRecord `json:"account_record"`
}

func getRPC(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error) {
	var req userRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	recs, status, err := statusFor(ctx, logger, store, game, req.UserID)
	if err != nil {
		return "", err
	}
	return encode(getResponse{Status: status, GameRecord: recs.Game, AccountRecord: recs.Account})
}

type auditListRequest struct {
	GameID string `json:"game_id"`
	UserID string `json:"user_id"`
	Scope  string `json:"scope"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

func auditListRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
	var req auditListRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	scope, err := scopeOrDefault(req.Scope)
	if err != nil {
		return "", err
	}
	limit, err := pageLimit(req.Limit)
	if err != nil {
		return "", err
	}
	names, err := namesFor(scope, game)
	if err != nil {
		return "", err
	}
	entries := make([]Audit, 0)
	cursor, err := listSystem(ctx, store, names.audit, limit, req.Cursor, func(object *api.StorageObject) error {
		var entry Audit
		if err := json.Unmarshal([]byte(object.Value), &entry); err != nil {
			return fmt.Errorf("%w: decode audit %s: %w", ErrInternal, object.Key, err)
		}
		if req.UserID == "" || entry.UserID == req.UserID {
			entries = append(entries, entry)
		}
		return nil
	}, func() int { return len(entries) })
	if err != nil {
		return "", err
	}
	return encode(struct {
		Entries []Audit `json:"entries"`
		Cursor  string  `json:"cursor"`
	}{entries, cursor})
}

type reportsListRequest struct {
	GameID string `json:"game_id"`
	Status string `json:"status"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

func reportsListRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
	var req reportsListRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	if req.Status != "" && req.Status != ReportOpen && req.Status != ReportResolved {
		return "", invalidArgument("status")
	}
	limit, err := pageLimit(req.Limit)
	if err != nil {
		return "", err
	}
	reports := make([]Report, 0)
	cursor, err := listSystem(ctx, store, Collection(game, ReportCollection), limit, req.Cursor, func(object *api.StorageObject) error {
		var report Report
		if err := json.Unmarshal([]byte(object.Value), &report); err != nil {
			return fmt.Errorf("%w: decode report %s: %w", ErrInternal, object.Key, err)
		}
		if req.Status == "" || report.Status == req.Status {
			reports = append(reports, report)
		}
		return nil
	}, func() int { return len(reports) })
	if err != nil {
		return "", err
	}
	return encode(struct {
		Reports []Report `json:"reports"`
		Cursor  string   `json:"cursor"`
	}{reports, cursor})
}

// maxListPages bounds the storage pages one filtered list call may read.
const maxListPages = 10

// listSystem pages a system-owned collection in key order (event ids and report
// ids are random or time ordered, never relied on for correctness). It asks for
// only the missing count per page, so the returned cursor never skips an object
// that visit did not keep, and stops after maxListPages pages: a filtered list
// may return fewer than limit entries together with a non-empty cursor.
func listSystem(ctx context.Context, store Store, collection string, limit int, cursor string,
	visit func(*api.StorageObject) error, kept func() int,
) (string, error) {
	for page := 0; page < maxListPages && kept() < limit; page++ {
		objects, next, err := store.StorageList(ctx, "", SystemUserID, collection, limit-kept(), cursor)
		if err != nil {
			return "", storageError("list "+collection, err)
		}
		for _, object := range objects {
			if err := visit(object); err != nil {
				return "", err
			}
		}
		cursor = next
		if next == "" {
			break
		}
	}
	return cursor, nil
}

type reportResolveRequest struct {
	GameID     string `json:"game_id"`
	ReportID   string `json:"report_id"`
	Actor      string `json:"actor"`
	Resolution string `json:"resolution"`
	Note       string `json:"note"`
}

func reportResolveRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
	var req reportResolveRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(req.ReportID) == "" || len(req.ReportID) > MaxReportRefLen {
		return "", invalidArgument("report_id")
	}
	if strings.TrimSpace(req.Actor) == "" || len(req.Actor) > econ.MaxActorLen {
		return "", invalidArgument("actor")
	}
	if strings.TrimSpace(req.Resolution) == "" || len(req.Resolution) > MaxReportResolutionLen {
		return "", invalidArgument("resolution")
	}
	if len(req.Note) > MaxReportNoteLen {
		return "", invalidArgument("note")
	}
	collection := Collection(game, ReportCollection)
	objects, err := store.StorageRead(ctx, []*runtime.StorageRead{{Collection: collection, Key: req.ReportID, UserID: SystemUserID}})
	if err != nil {
		return "", storageError("read report", err)
	}
	if len(objects) == 0 || objects[0] == nil {
		return "", fmt.Errorf("%w: report", ErrNotFound)
	}
	var before Report
	if err := json.Unmarshal([]byte(objects[0].Value), &before); err != nil || objects[0].Version == "" {
		return "", fmt.Errorf("%w: invalid report record", ErrInternal)
	}
	if before.Status == ReportResolved {
		return "", fmt.Errorf("%w: report already resolved", ErrAborted)
	}
	at := now()
	after := before
	after.Status, after.ResolvedAt, after.Actor = ReportResolved, at.Unix(), req.Actor
	after.Resolution, after.ResolutionNote = req.Resolution, req.Note
	afterData, err := json.Marshal(after)
	if err != nil {
		return "", storageError("encode report", err)
	}
	auditID, _, err := newEventID(at)
	if err != nil {
		return "", err
	}
	auditData, err := json.Marshal(Audit{
		AuditID: auditID, Action: ActionReportResolve, Scope: ScopeGame, Actor: req.Actor, Reason: req.Resolution,
		UserID: before.TargetUserID, Before: before, After: after, CreatedAt: at.Unix(),
	})
	if err != nil {
		return "", storageError("encode audit", err)
	}
	writes := []*runtime.StorageWrite{
		{Collection: collection, Key: req.ReportID, Value: string(afterData), Version: objects[0].Version},
		{Collection: Collection(game, AuditCollection), Key: auditID, Value: string(auditData), Version: "*"},
	}
	if _, _, err := store.MultiUpdate(ctx, nil, writes, nil, nil, false); err != nil {
		return "", storageError("resolve report", err)
	}
	return encode(okResponse{true})
}

type liftExpiredRequest struct {
	GameID string `json:"game_id"`
	Limit  int    `json:"limit"`
}

// moderation_lift_expired sweeps due account bans through the ban_until index.
// Each hit is re-checked in Go and lifted exactly like the lazy lift. One call
// reads at most maxIndexPages index pages of limit rows and follows the index
// cursor, so rows that keep failing do not hide the due bans behind them; more
// than maxIndexPages*limit permanently failing rows would still stall the sweep
// (the response reports them as failed).
func liftExpiredRPC(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error) {
	var req liftExpiredRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	if _, err := resolveGame(ctx, req.GameID); err != nil {
		return "", err
	}
	limit, err := pageLimit(req.Limit)
	if err != nil {
		return "", err
	}
	due, err := listDueAccountBans(ctx, logger, store, limit, now().Unix())
	if err != nil {
		return "", err
	}
	var lifted, failed int
	for _, userID := range due {
		ok, err := LiftIfExpired(ctx, store, userID)
		switch {
		case err != nil && !errors.Is(err, ErrAborted):
			failed++
			logger.Warn("moderation: sweep could not lift account ban of user %s: %v", userID, err)
		case ok:
			lifted++
		}
	}
	return encode(struct {
		Lifted int `json:"lifted"`
		Failed int `json:"failed"`
	}{lifted, failed})
}
