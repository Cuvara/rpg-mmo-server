package matchmaking

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Storage locations. Every collection goes through gamectx.Scoped, so the
// default game keeps the bare name and any other game uses "<game>.<name>".
const (
	// TicketCollection holds one ticket record per user and game, owned by
	// that user with permissions 0/0 (a client can neither read nor forge it).
	TicketCollection = "mm_ticket"
	// TicketKey is the single key inside TicketCollection. A user has at most
	// one live ticket per game: a requeue overwrites the record, and the older
	// ticket becomes stale because its id no longer matches.
	TicketKey = "current"
	// MatchCollection holds one system-owned record per match, keyed by the
	// random match id, with permissions 0/0.
	MatchCollection = "match"
)

// MatchPartyPrefix is the prefix of the party_id value a client sends in
// EnterWorldRequest to enter a matched instance: "m:<match id>". Storage party
// ids are hex and never contain ':'. The shared module's own constant for the
// gateway belongs to the gateway task.
const MatchPartyPrefix = "m:"

// Matchmaker property keys. The BeforeRt hook writes them server-side, so a
// client value for any of them is overwritten.
const (
	PropGame         = "game"
	PropContent      = "content"
	PropPartyID      = "party_id"
	PropPartyVersion = "party_version"
	// PropPartySize is numeric. Nakama hands numeric properties to the
	// processor as float64.
	PropPartySize = "party_size"
)

// Notification kinds and codes (ADR-37 decision 4: a notification carries
// {game, kind, ...} and no text). The subject is the kind.
const (
	KindMatchFound        = "match_found"
	KindMatchmakerTimeout = "matchmaker_timeout"
	KindMatchCancelled    = "match_cancelled"

	NotificationCodeMatchFound        = 3701
	NotificationCodeMatchmakerTimeout = 3702
	NotificationCodeMatchCancelled    = 3703
)

// TicketRecord is the stored ticket record.
type TicketRecord struct {
	Ticket  string `json:"ticket"`
	UserID  string `json:"user_id"`
	Content string `json:"content"`
	// PartyID is the storage party id, or empty for a solo ticket.
	PartyID string `json:"party_id"`
	// PartyVersion is the storage version of the party record when the ticket
	// was added. A party that changed since then no longer matches.
	PartyVersion string `json:"party_version"`
	// PartySize is the number of players the ticket stands for (1 when solo).
	PartySize int `json:"party_size"`
	// CreatedAt and ExpiresAt are Unix seconds.
	CreatedAt int64 `json:"created_at"`
	ExpiresAt int64 `json:"expires_at"`
}

// Match is the stored match record that match_get answers from.
type Match struct {
	ID      string `json:"id"`
	GameID  string `json:"game_id"`
	Content string `json:"content"`
	// Members are all matched users, the members of every party expanded.
	Members []string `json:"members"`
	// Tickets are the ticket ids that formed the match.
	Tickets []string `json:"tickets"`
	// CreatedAt and ExpiresAt are Unix seconds.
	CreatedAt int64 `json:"created_at"`
	ExpiresAt int64 `json:"expires_at"`
}

// newMatchID returns a random 128-bit hex match id. crypto/rand, not
// math/rand: the id is the bearer handle that lets a member enter the instance.
func newMatchID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate match id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// StripMatchPrefix returns the match id of a party_id value of the form
// "m:<match id>". The second result is false for any other value, including a
// bare "m:".
func StripMatchPrefix(partyID string) (string, bool) {
	id, ok := strings.CutPrefix(partyID, MatchPartyPrefix)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}

// readTicket loads a user's current ticket record and its storage version. An
// absent record returns nil, "" and no error.
func readTicket(ctx context.Context, nk nakamaAPI, game, userID string) (*TicketRecord, string, error) {
	collection := gamectx.Scoped(game, TicketCollection)
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: collection,
		Key:        TicketKey,
		UserID:     userID,
	}})
	if err != nil {
		return nil, "", fmt.Errorf("read ticket %s: %w", userID, err)
	}
	for _, o := range objs {
		if o.GetCollection() != collection || o.GetKey() != TicketKey {
			continue
		}
		var r TicketRecord
		if err := json.Unmarshal([]byte(o.GetValue()), &r); err != nil {
			return nil, "", fmt.Errorf("corrupt ticket record %s: %w", userID, err)
		}
		return &r, o.GetVersion(), nil
	}
	return nil, "", nil
}

// ticketWrite builds the storage write for a ticket record. The owner is the
// ticket's user; permissions 0/0 keep the record out of reach of a client.
// version is "" for an unconditional overwrite (a requeue), "*" for create-only
// or the version read for a compare-and-set.
func ticketWrite(game string, r *TicketRecord, version string) *runtime.StorageWrite {
	value, _ := json.Marshal(r) // TicketRecord has no unmarshalable field
	return &runtime.StorageWrite{
		Collection:      gamectx.Scoped(game, TicketCollection),
		Key:             TicketKey,
		UserID:          r.UserID,
		Value:           string(value),
		Version:         version,
		PermissionRead:  0,
		PermissionWrite: 0,
	}
}

// ticketDelete builds the delete of a user's ticket record at a known version.
func ticketDelete(game, userID, version string) *runtime.StorageDelete {
	return &runtime.StorageDelete{
		Collection: gamectx.Scoped(game, TicketCollection),
		Key:        TicketKey,
		UserID:     userID,
		Version:    version,
	}
}

// readPartyVersioned loads a party and its storage version. It reads the
// system-owned party record directly because social.GetParty does not return
// the version. An absent party returns nil, "" and no error.
func readPartyVersioned(ctx context.Context, nk nakamaAPI, game, partyID string) (*social.Party, string, error) {
	collection := gamectx.Scoped(game, social.PartyCollection)
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: collection,
		Key:        partyID,
		UserID:     "", // system-owned
	}})
	if err != nil {
		return nil, "", fmt.Errorf("read party %s: %w", partyID, err)
	}
	for _, o := range objs {
		if o.GetCollection() != collection || o.GetKey() != partyID {
			continue
		}
		var p social.Party
		if err := json.Unmarshal([]byte(o.GetValue()), &p); err != nil {
			return nil, "", fmt.Errorf("corrupt party record %s: %w", partyID, err)
		}
		return &p, o.GetVersion(), nil
	}
	return nil, "", nil
}

// readMatch loads a match record and its storage version. An absent record
// returns nil, "" and no error.
func readMatch(ctx context.Context, nk nakamaAPI, game, matchID string) (*Match, string, error) {
	collection := gamectx.Scoped(game, MatchCollection)
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: collection,
		Key:        matchID,
		UserID:     "", // system-owned
	}})
	if err != nil {
		return nil, "", fmt.Errorf("read match %s: %w", matchID, err)
	}
	for _, o := range objs {
		if o.GetCollection() != collection || o.GetKey() != matchID {
			continue
		}
		var m Match
		if err := json.Unmarshal([]byte(o.GetValue()), &m); err != nil {
			return nil, "", fmt.Errorf("corrupt match record %s: %w", matchID, err)
		}
		return &m, o.GetVersion(), nil
	}
	return nil, "", nil
}

// matchWrite builds the create-only write of a match record: system-owned,
// permissions 0/0, version "*" so an id collision can never overwrite a match.
func matchWrite(game string, m *Match) *runtime.StorageWrite {
	value, _ := json.Marshal(m) // Match has no unmarshalable field
	return &runtime.StorageWrite{
		Collection:      gamectx.Scoped(game, MatchCollection),
		Key:             m.ID,
		UserID:          "", // system-owned: no client may read or write it directly
		Value:           string(value),
		Version:         "*",
		PermissionRead:  0,
		PermissionWrite: 0,
	}
}

// notify sends one non-persistent notification per user. Content is
// {game, kind, ...extra} and carries no text (ADR-37 decision 4); game and kind
// always win over a same-named extra key. Empty user ids are skipped.
func notify(ctx context.Context, nk nakamaAPI, game, kind string, code int, userIDs []string, extra map[string]interface{}) error {
	sends := make([]*runtime.NotificationSend, 0, len(userIDs))
	for _, userID := range userIDs {
		if userID == "" {
			continue
		}
		content := make(map[string]interface{}, len(extra)+2)
		for k, v := range extra {
			content[k] = v
		}
		content["game"] = game
		content["kind"] = kind
		sends = append(sends, &runtime.NotificationSend{
			UserID:     userID,
			Subject:    kind,
			Content:    content,
			Code:       code,
			Persistent: false,
		})
	}
	if len(sends) == 0 {
		return nil
	}
	if err := nk.NotificationsSend(ctx, sends); err != nil {
		return fmt.Errorf("send %s notifications: %w", kind, err)
	}
	return nil
}
