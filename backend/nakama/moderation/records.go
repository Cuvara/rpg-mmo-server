package moderation

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
)

// Storage names. The first four are game scoped: every use goes through
// Collection (gamectx.Scoped), so the default game keeps the bare names and any
// other game gets "<game>.<name>". The three Account* names are stack level and
// are NEVER passed through gamectx.Scoped (ADR-37 decision 3): an account ban
// acts on every game, so it is one record per user for the whole stack.
const (
	RecordCollection = "moderation"
	AuditCollection  = "moderation_audit"
	EventCollection  = "moderation_event"
	ReportCollection = "moderation_report"

	AccountRecordCollection = "account_moderation"
	AccountAuditCollection  = "account_moderation_audit"
	AccountEventCollection  = "account_moderation_event"

	// StreamModeNotifications is the value of Nakama's server-side stream mode
	// for a user's notification stream (subject = user id). Every socket of a
	// user is present on it. The value is Nakama server code that nakama-common
	// does not export: it is "to verify on a running Nakama" (doc.go).
	StreamModeNotifications uint8 = 0

	// RecordKey is the key of the per-user current record in both scopes.
	RecordKey = "current"

	// SystemUserID owns system objects (audit, event, report) in Nakama
	// storage listings; the empty owner in a write maps to it.
	SystemUserID = "00000000-0000-0000-0000-000000000000"

	ScopeGame    = "game"
	ScopeAccount = "account"

	// PermanentUntil is 9999-12-31T23:59:59Z. It is a sentinel, not a timer.
	PermanentUntil int64 = 253402300799
	// MaxDurationSeconds bounds a timed restriction (10 years).
	MaxDurationSeconds int64 = 10 * 365 * 24 * 60 * 60

	// Index names (registered by Register in the RPC leg). One event index per
	// allowed game plus one for the account events and one over the account
	// ban_until. See doc.go for the "to verify on a running Nakama" caveat.
	AccountEventIndex    = "account_moderation_event_seq"
	AccountBanUntilIndex = "account_moderation_ban_until"
	eventIndexPrefix     = "moderation_event_seq."

	// Event kinds (ADR-37 decision 3). There is no unban/unmute kind: a lift
	// event carries What instead.
	KindBan  = "ban"
	KindKick = "kick"
	KindMute = "mute"
	KindLift = "lift"

	// Audit actions.
	ActionBan         = "ban"
	ActionMute        = "mute"
	ActionLiftBan     = "lift_ban"
	ActionLiftMute    = "lift_mute"
	ActionKick        = "kick"
	ActionLiftExpired = "lift_expired"
	// ActionReportResolve is written by the report RPC leg.
	ActionReportResolve = "report_resolve"
)

// now is injected by tests; production uses the wall clock. Tests overriding it
// must restore it and must not run in parallel with other clock overrides.
var now = time.Now

// Collection scopes a game-level moderation name with ADR-33's default-game
// rule. Never use it for the Account* names.
func Collection(game, name string) string { return gamectx.Scoped(game, name) }

// EventIndex names the per-game event index over Collection(game, EventCollection).
func EventIndex(game string) string { return eventIndexPrefix + game }

// GameRecord is the per-game, per-user current record. Zero timers mean none.
type GameRecord struct {
	MuteUntil int64  `json:"mute_until"`
	BanUntil  int64  `json:"ban_until"`
	Reason    string `json:"reason"`
	Actor     string `json:"actor"`
	UpdatedAt int64  `json:"updated_at"`
}

// AccountRecord is the stack-level, per-user current record. NativeBan means
// Nakama's own ban (UsersBanId) is applied for this record, even after its
// timer has passed and until the lazy lift runs.
type AccountRecord struct {
	BanUntil  int64  `json:"ban_until"`
	Reason    string `json:"reason"`
	Actor     string `json:"actor"`
	UpdatedAt int64  `json:"updated_at"`
	NativeBan bool   `json:"native_ban"`
}

// Status describes the restrictions of one user in one game at one instant.
// Every until field is zero when that restriction is not active at that
// instant. Muted covers the game mute only; chat must also refuse when Banned
// (a banned user must not talk), so callers check both.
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

// Audit is append-only operator history. Before and After are the record
// snapshots of the scope (null when there was none, or for a kick of a user
// without a record).
type Audit struct {
	AuditID   string `json:"audit_id"`
	Action    string `json:"action"`
	Scope     string `json:"scope"`
	Actor     string `json:"actor"`
	Reason    string `json:"reason"`
	UserID    string `json:"user_id"`
	Before    any    `json:"before"`
	After     any    `json:"after"`
	CreatedAt int64  `json:"created_at"`
}

// Event is the append-only gateway feed. Seq and EventID order by creation
// time. What is set on lift events only ("ban", "mute").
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

// Report is a system-owned player report. Resolution updates are version checked.
type Report struct {
	ReportID       string `json:"report_id"`
	ReporterID     string `json:"reporter_id"`
	TargetUserID   string `json:"target_user_id"`
	Reason         string `json:"reason"`
	Note           string `json:"note,omitempty"`
	ChannelID      string `json:"channel_id,omitempty"`
	MessageID      string `json:"message_id,omitempty"`
	Status         string `json:"status"`
	CreatedAt      int64  `json:"created_at"`
	ResolvedAt     int64  `json:"resolved_at,omitempty"`
	Actor          string `json:"actor,omitempty"`
	Resolution     string `json:"resolution,omitempty"`
	ResolutionNote string `json:"resolution_note,omitempty"`
}

// scopeNames are the three storage names of one scope.
type scopeNames struct {
	scope, record, audit, event string
}

func namesFor(scope, game string) (scopeNames, error) {
	switch scope {
	case ScopeGame, "":
		return scopeNames{ScopeGame, Collection(game, RecordCollection), Collection(game, AuditCollection), Collection(game, EventCollection)}, nil
	case ScopeAccount:
		return scopeNames{ScopeAccount, AccountRecordCollection, AccountAuditCollection, AccountEventCollection}, nil
	}
	return scopeNames{}, invalidArgument("scope")
}

func newEventID(at time.Time) (string, int64, error) {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", 0, fmt.Errorf("%w: event id: %w", ErrInternal, err)
	}
	seq := at.UnixNano()
	return fmt.Sprintf("%020d-%s", seq, hex.EncodeToString(suffix[:])), seq, nil
}

// active reports whether a timer is running at at. Zero is none; the permanent
// sentinel never expires.
func active(until int64, at time.Time) bool {
	return until == PermanentUntil || until > at.Unix()
}

func activeUntil(until int64, at time.Time) int64 {
	if active(until, at) {
		return until
	}
	return 0
}

// newStatus derives a Status from the raw until values at an instant.
func newStatus(gameBan, accountBan, mute int64, at time.Time) Status {
	s := Status{
		GameBanUntil:    activeUntil(gameBan, at),
		AccountBanUntil: activeUntil(accountBan, at),
		MuteUntil:       activeUntil(mute, at),
	}
	return s.derive(at)
}

// derive recomputes the booleans and the combined BanUntil from the until fields.
func (s Status) derive(at time.Time) Status {
	s.GameBanUntil = activeUntil(s.GameBanUntil, at)
	s.AccountBanUntil = activeUntil(s.AccountBanUntil, at)
	s.MuteUntil = activeUntil(s.MuteUntil, at)
	s.GameBanned = s.GameBanUntil != 0
	s.AccountBanned = s.AccountBanUntil != 0
	s.Banned = s.GameBanned || s.AccountBanned
	s.Muted = s.MuteUntil != 0
	s.BanUntil = s.GameBanUntil
	if s.AccountBanUntil > s.BanUntil {
		s.BanUntil = s.AccountBanUntil
	}
	return s
}
