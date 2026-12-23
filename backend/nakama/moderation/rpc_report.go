package moderation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Rate limit of report_player, per authenticated user. A report is a storage
// write that a human must later read, so the budget is small: a burst of 3 (a
// player reporting a few spammers in one sitting) and then one per minute.
const (
	ReportRatePerSec = 1.0 / 60
	ReportBurst      = 3
	// ReportIdleTTL is how long an idle user's bucket is kept. It exceeds the
	// refill time of a full bucket (ReportBurst / ReportRatePerSec = 3 min), so
	// eviction never hands anyone a free reset.
	ReportIdleTTL = 10 * time.Minute
)

// reportLimiter is a package singleton for the same reason as the social
// limiter: Nakama builds RPC handlers as plain functions. Per process, not per
// cluster (accepted for the single-instance MVP).
var reportLimiter = ratelimit.NewLimiter(ReportRatePerSec, ReportBurst, ReportIdleTTL)

func init() { reportLimiter.StartCleanup(time.Minute) }

type reportPlayerRequest struct {
	TargetUserID string `json:"target_user_id"`
	Reason       string `json:"reason"`
	Note         string `json:"note"`
	ChannelID    string `json:"channel_id"`
	MessageID    string `json:"message_id"`
}

// reportPlayerRPC is the one client-callable RPC: it stores a report for review
// under the caller's session game. It writes the report object only.
func reportPlayerRPC(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error) {
	reporter := econ.SessionUserID(ctx)
	if reporter == "" {
		return "", ErrUnauthenticated
	}
	if !reportLimiter.Allow(reporter) {
		return "", ErrRateLimited
	}
	var req reportPlayerRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, "")
	if err != nil {
		return "", err
	}
	switch {
	case strings.TrimSpace(req.TargetUserID) == "" || len(req.TargetUserID) > MaxReportRefLen:
		return "", invalidArgument("target_user_id")
	case req.TargetUserID == reporter:
		return "", invalidArgument("target_user_id")
	case strings.TrimSpace(req.Reason) == "" || len(req.Reason) > MaxReportReasonLen:
		return "", invalidArgument("reason")
	case len(req.Note) > MaxReportNoteLen:
		return "", invalidArgument("note")
	case len(req.ChannelID) > MaxReportRefLen:
		return "", invalidArgument("channel_id")
	case len(req.MessageID) > MaxReportRefLen:
		return "", invalidArgument("message_id")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", fmt.Errorf("%w: report id: %w", ErrInternal, err)
	}
	reportID := hex.EncodeToString(id[:])
	data, err := json.Marshal(Report{
		ReportID: reportID, ReporterID: reporter, TargetUserID: req.TargetUserID, Reason: req.Reason, Note: req.Note,
		ChannelID: req.ChannelID, MessageID: req.MessageID, Status: ReportOpen, CreatedAt: now().Unix(),
	})
	if err != nil {
		return "", storageError("encode report", err)
	}
	_, err = store.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection: Collection(game, ReportCollection), Key: reportID, Value: string(data),
		Version: "*", PermissionRead: 0, PermissionWrite: 0,
	}})
	if err != nil {
		logger.Warn("moderation: store report failed: %v", err)
		return "", storageError("store report", err)
	}
	return encode(struct {
		ReportID string `json:"report_id"`
	}{reportID})
}
