package transfer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// --- fake Nakama -------------------------------------------------------------

// testMatchID is a well-formed match id: 128 bits as lowercase hex, the shape
// backend/nakama/matchmaking mints.
const testMatchID = "0123456789abcdef0123456789abcdef"

// testNow is the fixed clock the match tests run on, on a whole second so a
// Unix-seconds expires_at lands exactly where the test puts it.
var testNow = time.Unix(1_900_000_000, 0)

func fixedClock() time.Time { return testNow }

// fakeRPCError is a non-2xx reply from the fake Nakama.
type fakeRPCError struct {
	status int
	body   string
}

// fakeNakama serves party_get and match_get the way the Nakama modules do:
// double-encoded request body, {"payload":"<json>"} reply, runtime.Error codes
// in the JSON body of a failure.
type fakeNakama struct {
	t *testing.T

	mu       sync.Mutex
	matches  map[string]matchGetResponse // by bare match id
	matchErr map[string]fakeRPCError     // by bare match id
	parties  map[string][]string         // storage party id -> members
	// rawMatchReply, when set, is written as the match_get payload verbatim.
	rawMatchReply string

	matchCalls int32
	partyCalls int32
	lastQuery  string
	lastMatch  map[string]string
}

func newFakeNakama(t *testing.T) *fakeNakama {
	return &fakeNakama{
		t:        t,
		matches:  make(map[string]matchGetResponse),
		matchErr: make(map[string]fakeRPCError),
		parties:  make(map[string][]string),
	}
}

func (f *fakeNakama) addMatch(id, game, content string, expiresAt time.Time, members ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.matches[id] = matchGetResponse{
		MatchID:   id,
		GameID:    game,
		Content:   content,
		Members:   members,
		CreatedAt: expiresAt.Add(-120 * time.Second).Unix(),
		ExpiresAt: expiresAt.Unix(),
	}
}

func (f *fakeNakama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var inner string
	if err := json.NewDecoder(r.Body).Decode(&inner); err != nil {
		f.t.Errorf("RPC body is not a JSON string: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(inner), &payload); err != nil {
		f.t.Errorf("RPC payload is not a JSON object: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastQuery = r.URL.RawQuery
	w.Header().Set("Content-Type", "application/json")

	switch r.URL.Path {
	case "/v2/rpc/match_get":
		atomic.AddInt32(&f.matchCalls, 1)
		f.lastMatch = payload
		id := payload["match_id"]
		if e, ok := f.matchErr[id]; ok {
			w.WriteHeader(e.status)
			_, _ = w.Write([]byte(e.body))
			return
		}
		if f.rawMatchReply != "" {
			writeEnvelope(w, f.rawMatchReply)
			return
		}
		m, ok := f.matches[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"match not found","code":5,"message":"match not found"}`))
			return
		}
		body, _ := json.Marshal(m)
		writeEnvelope(w, string(body))
	case "/v2/rpc/party_get":
		atomic.AddInt32(&f.partyCalls, 1)
		id := payload["party_id"]
		members, ok := f.parties[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"party not found","code":5,"message":"party not found"}`))
			return
		}
		body, _ := json.Marshal(partyGetResponse{PartyID: id, LeaderID: members[0], Members: members})
		writeEnvelope(w, string(body))
	default:
		f.t.Errorf("unexpected RPC path %s", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func writeEnvelope(w http.ResponseWriter, payload string) {
	body, _ := json.Marshal(map[string]string{"payload": payload})
	_, _ = w.Write(body)
}

// newTestNakamaParty starts the fake and returns a checker on the fixed clock.
func newTestNakamaParty(t *testing.T, fake *fakeNakama, httpKey string) *NakamaParty {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	p := NewNakamaParty(srv.URL, httpKey, 0)
	p.now = fixedClock
	return p
}

// --- tests -------------------------------------------------------------------

func TestMatchPartyPrefixMatchesNakama(t *testing.T) {
	// backend/nakama/matchmaking.MatchPartyPrefix is "m:". The gateway module
	// cannot import the Nakama plugin, so the literal is pinned here.
	if MatchPartyPrefix != "m:" {
		t.Fatalf("MatchPartyPrefix = %q, want %q", MatchPartyPrefix, "m:")
	}
}

func TestMatchIDFromPartyID(t *testing.T) {
	tests := []struct {
		partyID string
		wantID  string
		wantOK  bool
	}{
		{partyID: "m:" + testMatchID, wantID: testMatchID, wantOK: true},
		{partyID: "m:x", wantID: "x", wantOK: true},
		{partyID: "m:", wantOK: false},
		{partyID: "", wantOK: false},
		{partyID: "8f14e45f", wantOK: false},
		{partyID: "M:" + testMatchID, wantOK: false},
		{partyID: "xm:" + testMatchID, wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.partyID, func(t *testing.T) {
			id, ok := MatchIDFromPartyID(tt.partyID)
			if id != tt.wantID || ok != tt.wantOK {
				t.Fatalf("MatchIDFromPartyID(%q) = %q, %v; want %q, %v", tt.partyID, id, ok, tt.wantID, tt.wantOK)
			}
		})
	}
}

func TestMatchGetRequestShape(t *testing.T) {
	const httpKey = "k&ey=1 2"
	tests := []struct {
		name     string
		game     string
		matchID  string
		wantGame string
	}{
		{name: "default game, prefixed id", game: "", matchID: "m:" + testMatchID, wantGame: "cuvara"},
		{name: "explicit default game, bare id", game: "cuvara", matchID: testMatchID, wantGame: "cuvara"},
		{name: "other game", game: "ember", matchID: "m:" + testMatchID, wantGame: "ember"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeNakama(t)
			fake.addMatch(testMatchID, tt.wantGame, "dungeon_01", testNow.Add(time.Minute), "u1")
			p := newTestNakamaParty(t, fake, httpKey)

			if _, err := p.GetMatch(context.Background(), tt.game, tt.matchID); err != nil {
				t.Fatalf("GetMatch: %v", err)
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if got := fake.lastMatch["match_id"]; got != testMatchID {
				t.Errorf("match_id sent = %q, want the bare id %q", got, testMatchID)
			}
			if got := fake.lastMatch["game_id"]; got != tt.wantGame {
				t.Errorf("game_id sent = %q, want %q", got, tt.wantGame)
			}
			if want := "http_key=k%26ey%3D1+2"; fake.lastQuery != want {
				t.Errorf("query = %q, want %q", fake.lastQuery, want)
			}
		})
	}
}

func TestMatchGetErrorsAreClassified(t *testing.T) {
	tests := []struct {
		name        string
		rpcErr      *fakeRPCError
		rawReply    string
		expiresAt   time.Time
		replyGame   string
		wantUnknown bool
		wantExpired bool
	}{
		{name: "unknown match, 404", rpcErr: &fakeRPCError{http.StatusNotFound, `{"code":5,"message":"match not found"}`}, wantUnknown: true},
		{name: "unknown match, unmapped status", rpcErr: &fakeRPCError{http.StatusInternalServerError, `{"code":5,"message":"match not found"}`}, wantUnknown: true},
		{name: "404 without a code", rpcErr: &fakeRPCError{http.StatusNotFound, `<html>404</html>`}, wantUnknown: true},
		{name: "expired, code 9", rpcErr: &fakeRPCError{http.StatusBadRequest, `{"code":9,"message":"match expired"}`}, wantExpired: true},
		{name: "expired, 200 with past expires_at", expiresAt: testNow.Add(-time.Second), wantExpired: true},
		{name: "expired, 200 with expires_at now", expiresAt: testNow, wantExpired: true},
		{name: "other game in the reply", expiresAt: testNow.Add(time.Minute), replyGame: "ember", wantUnknown: true},
		{name: "empty reply", rawReply: `{}`, wantUnknown: true},
		{name: "internal error, code 13", rpcErr: &fakeRPCError{http.StatusInternalServerError, `{"code":13,"message":"internal error"}`}},
		{name: "internal error wearing a 404", rpcErr: &fakeRPCError{http.StatusNotFound, `{"code":13,"message":"internal error"}`}},
		{name: "server-only, code 7", rpcErr: &fakeRPCError{http.StatusForbidden, `{"code":7,"message":"server-to-server only"}`}},
		{name: "invalid payload, code 3", rpcErr: &fakeRPCError{http.StatusBadRequest, `{"code":3,"message":"invalid payload"}`}},
		{name: "503 without a code", rpcErr: &fakeRPCError{http.StatusServiceUnavailable, `<html>503</html>`}},
		{name: "undecodable payload", rawReply: `not json`},
		{name: "reply for another match", rawReply: `{"match_id":"ffffffffffffffffffffffffffffffff","game_id":"cuvara","content":"dungeon_01","members":["u1"],"expires_at":1900000060}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeNakama(t)
			if tt.rpcErr != nil {
				fake.matchErr[testMatchID] = *tt.rpcErr
			}
			fake.rawMatchReply = tt.rawReply
			if tt.rpcErr == nil && tt.rawReply == "" {
				game := tt.replyGame
				if game == "" {
					game = "cuvara"
				}
				fake.addMatch(testMatchID, game, "dungeon_01", tt.expiresAt, "u1")
			}
			p := newTestNakamaParty(t, fake, "testkey")

			_, err := p.GetMatch(context.Background(), "cuvara", testMatchID)
			switch {
			case tt.wantExpired:
				if !errors.Is(err, ErrMatchExpired) || !errors.Is(err, ErrPartyUnknown) {
					t.Fatalf("err = %v, want ErrMatchExpired wrapping ErrPartyUnknown", err)
				}
			case tt.wantUnknown:
				if !errors.Is(err, ErrPartyUnknown) || errors.Is(err, ErrMatchExpired) {
					t.Fatalf("err = %v, want ErrPartyUnknown and not ErrMatchExpired", err)
				}
			default:
				if err == nil {
					t.Fatal("want an error")
				}
				if errors.Is(err, ErrPartyUnknown) || errors.Is(err, ErrNotAPartyMember) {
					t.Fatalf("an outage was classified as a client fault: %v", err)
				}
			}
		})
	}
}

func TestMatchGetTransportFailureIsNotASentinel(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens any more

	_, err := NewNakamaParty(url, "testkey", 0).GetMatch(context.Background(), "cuvara", testMatchID)
	if err == nil {
		t.Fatal("want a transport error")
	}
	if errors.Is(err, ErrPartyUnknown) || errors.Is(err, ErrNotAPartyMember) {
		t.Fatalf("a transport failure was classified as a client fault: %v", err)
	}
}

func TestBareMatchPrefixIsUnknownWithoutAnyCall(t *testing.T) {
	fake := newFakeNakama(t)
	fake.parties["m:"] = []string{"u1"} // must never be consulted
	p := newTestNakamaParty(t, fake, "testkey")

	if _, err := p.IsMember(context.Background(), "cuvara", "m:", "u1"); !errors.Is(err, ErrPartyUnknown) {
		t.Fatalf("IsMember err = %v, want ErrPartyUnknown", err)
	}
	if _, err := p.CheckEntry(context.Background(), "cuvara", "m:", "u1", "dungeon_01"); !errors.Is(err, ErrPartyUnknown) {
		t.Fatalf("CheckEntry err = %v, want ErrPartyUnknown", err)
	}
	if _, err := p.GetMatch(context.Background(), "cuvara", "m:"); !errors.Is(err, ErrPartyUnknown) {
		t.Fatalf("GetMatch err = %v, want ErrPartyUnknown", err)
	}
	if m, pc := atomic.LoadInt32(&fake.matchCalls), atomic.LoadInt32(&fake.partyCalls); m != 0 || pc != 0 {
		t.Fatalf("calls: match_get=%d party_get=%d, want 0 and 0", m, pc)
	}
}

func TestIsMemberDispatchesOnThePrefix(t *testing.T) {
	tests := []struct {
		name          string
		partyID       string
		userID        string
		wantMember    bool
		wantMatchCall int32
		wantPartyCall int32
	}{
		{name: "match member", partyID: "m:" + testMatchID, userID: "u2", wantMember: true, wantMatchCall: 1},
		{name: "match non-member", partyID: "m:" + testMatchID, userID: "intruder", wantMatchCall: 1},
		{name: "storage party member", partyID: "8f14e45f", userID: "u1", wantMember: true, wantPartyCall: 1},
		{name: "storage party non-member", partyID: "8f14e45f", userID: "intruder", wantPartyCall: 1},
		// A storage party id that merely contains the match id is a storage
		// party: only the prefix selects match_get.
		{name: "bare match id is a storage party id", partyID: testMatchID, userID: "u1", wantMember: true, wantPartyCall: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeNakama(t)
			fake.addMatch(testMatchID, "cuvara", "dungeon_01", testNow.Add(time.Minute), "u1", "u2")
			fake.parties["8f14e45f"] = []string{"u1", "u2"}
			fake.parties[testMatchID] = []string{"u1"}
			p := newTestNakamaParty(t, fake, "testkey")

			member, err := p.IsMember(context.Background(), "cuvara", tt.partyID, tt.userID)
			if err != nil {
				t.Fatalf("IsMember: %v", err)
			}
			if member != tt.wantMember {
				t.Fatalf("member = %v, want %v", member, tt.wantMember)
			}
			if got := atomic.LoadInt32(&fake.matchCalls); got != tt.wantMatchCall {
				t.Errorf("match_get calls = %d, want %d", got, tt.wantMatchCall)
			}
			if got := atomic.LoadInt32(&fake.partyCalls); got != tt.wantPartyCall {
				t.Errorf("party_get calls = %d, want %d", got, tt.wantPartyCall)
			}
		})
	}
}

func TestCheckEntry(t *testing.T) {
	expires := testNow.Add(90 * time.Second)
	tests := []struct {
		name         string
		partyID      string
		userID       string
		contentID    string
		wantMember   bool
		wantDeadline time.Time
		wantMismatch bool
		wantPartyGet bool
	}{
		{name: "matched member, right content", partyID: "m:" + testMatchID, userID: "u1", contentID: "dungeon_01", wantMember: true, wantDeadline: expires},
		{name: "matched member, other content", partyID: "m:" + testMatchID, userID: "u1", contentID: "dungeon_02", wantMismatch: true},
		// Membership is checked before content: a non-member must not learn
		// which content the match is for.
		{name: "non-member, other content", partyID: "m:" + testMatchID, userID: "intruder", contentID: "dungeon_02"},
		{name: "non-member, right content", partyID: "m:" + testMatchID, userID: "intruder", contentID: "dungeon_01"},
		// A storage party has no deadline and no content check.
		{name: "storage party member", partyID: "8f14e45f", userID: "u1", contentID: "anything", wantMember: true, wantPartyGet: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeNakama(t)
			fake.addMatch(testMatchID, "cuvara", "dungeon_01", expires, "u1", "u2")
			fake.parties["8f14e45f"] = []string{"u1"}
			p := newTestNakamaParty(t, fake, "testkey")

			entry, err := p.CheckEntry(context.Background(), "", tt.partyID, tt.userID, tt.contentID)
			if tt.wantMismatch {
				if !errors.Is(err, ErrMatchContentMismatch) || !errors.Is(err, ErrNotAPartyMember) {
					t.Fatalf("err = %v, want ErrMatchContentMismatch wrapping ErrNotAPartyMember", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckEntry: %v", err)
			}
			if entry.Member != tt.wantMember || !entry.Deadline.Equal(tt.wantDeadline) {
				t.Fatalf("entry = %+v, want member=%v deadline=%v", entry, tt.wantMember, tt.wantDeadline)
			}
			if got := atomic.LoadInt32(&fake.partyCalls) == 1; got != tt.wantPartyGet {
				t.Errorf("party_get called = %v, want %v", got, tt.wantPartyGet)
			}
			if tt.wantPartyGet && atomic.LoadInt32(&fake.matchCalls) != 0 {
				t.Error("a storage party id reached match_get")
			}
		})
	}
}

func TestMatchErrorMessagesNameTheMatch(t *testing.T) {
	// The refusal text reaches logs; it should say what was refused.
	if !strings.Contains(ErrMatchExpired.Error(), "match expired") {
		t.Fatalf("ErrMatchExpired = %q", ErrMatchExpired)
	}
	if !strings.Contains(ErrMatchContentMismatch.Error(), "different content") {
		t.Fatalf("ErrMatchContentMismatch = %q", ErrMatchContentMismatch)
	}
}
