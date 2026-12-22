package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// testEnv is one Hooks with every dependency faked and reachable from the test.
type testEnv struct {
	h     *Hooks
	nk    *fakeNK
	log   *fakeLogger
	clock *fakeClock
	mod   *fakeModeration
	party *fakeParties
	guild *fakeGuilds
	block *fakeBlocks
	deps  Deps
}

func newEnv(t *testing.T, tweak ...func(*testEnv)) *testEnv {
	t.Helper()
	e := &testEnv{
		nk:    newFakeNK(userA, userB, userC),
		log:   &fakeLogger{},
		clock: newFakeClock(),
		mod:   &fakeModeration{muted: map[string]bool{}, banned: map[string]bool{}},
		party: &fakeParties{members: map[string][]string{
			gameDefault + "/" + partyID: {userA, userB},
			gameOther + "/" + partyID:   {userA, userB},
		}},
		guild: &fakeGuilds{
			games:   map[string]string{guildID: gameDefault, otherGuildID: gameOther},
			members: map[string][]string{guildID: {userA}, otherGuildID: {userA}},
		},
		block: &fakeBlocks{blocked: map[string]bool{}},
	}
	e.deps = Deps{
		Filter:     NewFilter(nil),
		Limiter:    NewSendLimiter(),
		Parties:    e.party,
		Guilds:     e.guild,
		Moderation: e.mod,
		Blocks:     e.block,
		Now:        e.clock.Now,
		Logger:     e.log,
	}
	for _, f := range tweak {
		f(e)
	}
	h, err := New(e.deps)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	e.h = h
	return e
}

func (e *testEnv) join(ctx context.Context, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	return e.h.BeforeChannelJoin(ctx, e.log, nil, e.nk, in)
}

func (e *testEnv) send(ctx context.Context, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	return e.h.BeforeChannelMessageSend(ctx, e.log, nil, e.nk, in)
}

func (e *testEnv) history(ctx context.Context, channelID string) (*api.ListChannelMessagesRequest, error) {
	return e.h.BeforeListChannelMessages(ctx, e.log, nil, e.nk, &api.ListChannelMessagesRequest{ChannelId: channelID})
}

func wantCode(t *testing.T, err error, code int) {
	t.Helper()
	if code == 0 {
		if err != nil {
			t.Fatalf("error = %v, want none", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("no error, want code %d", code)
	}
	if got := codeOf(err); got != code {
		t.Fatalf("error = %v (code %d), want code %d", err, got, code)
	}
}

func independentWhisperRoom(game, a, b string) string {
	lo, hi := a, b
	if b < a {
		lo, hi = b, a
	}
	sum := sha256.Sum256([]byte(game + "|" + lo + "|" + hi))
	return "w." + hex.EncodeToString(sum[:])[:40]
}

// ---------------------------------------------------------------------------
// Join
// ---------------------------------------------------------------------------

func TestBeforeChannelJoin(t *testing.T) {
	tests := []struct {
		name   string
		user   string
		game   string // session game; "" = default
		typ    rtapi.ChannelJoin_Type
		target string
		tweak  func(*testEnv)
		want   int // 0 = allowed
	}{
		{name: "zone allowed with no catalog", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_01"},
		{name: "zone allowed in non-default game", user: userA, game: gameOther, typ: rtapi.ChannelJoin_ROOM, target: "zone.example1.map_01"},
		{name: "zone of another game refused", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "zone.example1.map_01", want: 7},
		{name: "zone of default game refused from other game", user: userA, game: gameOther, typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_01", want: 7},
		{
			name: "unknown map refused when catalog set", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_99", want: 7,
			tweak: func(e *testEnv) { e.deps.Maps = fakeMaps{"cuvara/map_01": true} },
		},
		{
			name: "known map allowed when catalog set", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_01",
			tweak: func(e *testEnv) { e.deps.Maps = fakeMaps{"cuvara/map_01": true} },
		},
		{name: "party member allowed", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "party.cuvara." + partyID},
		{name: "party non-member refused", user: userC, typ: rtapi.ChannelJoin_ROOM, target: "party.cuvara." + partyID, want: 7},
		{name: "party room of another game refused", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "party.example1." + partyID, want: 7},
		{name: "party unknown id refused", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "party.cuvara.ffffffffffffffffffffffffffffffff", want: 7},
		{
			name: "nil party reader refuses party join", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "party.cuvara." + partyID, want: 7,
			tweak: func(e *testEnv) { e.deps.Parties = nil },
		},
		{
			name: "party reader failure is internal", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "party.cuvara." + partyID, want: 13,
			tweak: func(e *testEnv) { e.party.err = errors.New("db down: secret detail") },
		},
		{name: "guild member allowed", user: userA, typ: rtapi.ChannelJoin_GROUP, target: guildID},
		{name: "guild non-member refused", user: userB, typ: rtapi.ChannelJoin_GROUP, target: guildID, want: 7},
		{name: "guild of another game refused", user: userA, typ: rtapi.ChannelJoin_GROUP, target: otherGuildID, want: 7},
		{name: "unknown guild refused", user: userA, typ: rtapi.ChannelJoin_GROUP, target: "cccccccc-cccc-4ccc-8ccc-cccccccccccc", want: 7},
		{name: "guild id not a uuid", user: userA, typ: rtapi.ChannelJoin_GROUP, target: "not-a-group", want: 3},
		{
			name: "nil guild reader refuses guild join", user: userA, typ: rtapi.ChannelJoin_GROUP, target: guildID, want: 7,
			tweak: func(e *testEnv) { e.deps.Guilds = nil },
		},
		{
			name: "guild reader failure is internal", user: userA, typ: rtapi.ChannelJoin_GROUP, target: guildID, want: 13,
			tweak: func(e *testEnv) { e.guild.err = errors.New("db down") },
		},
		{name: "direct message join refused", user: userA, typ: rtapi.ChannelJoin_DIRECT_MESSAGE, target: userB, want: 7},
		{name: "raw w room refused", user: userA, typ: rtapi.ChannelJoin_ROOM, target: independentWhisperRoom(gameDefault, userA, userB), want: 3},
		{name: "malformed whisper target refused", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "whisper.not-a-uuid", want: 3},
		{name: "unknown room name refused", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "lobby", want: 3},
		{name: "unspecified type refused", user: userA, typ: rtapi.ChannelJoin_TYPE_UNSPECIFIED, target: "zone.cuvara.map_01", want: 3},
		{name: "no user id refused", user: "", typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_01", want: 7},
		{name: "game not on allow-list refused", user: userA, game: "zzzz", typ: rtapi.ChannelJoin_ROOM, target: "zone.zzzz.map_01", want: 3},
		{
			name: "muted caller refused", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_01", want: 7,
			tweak: func(e *testEnv) { e.mod.muted[gameDefault+"/"+userA] = true },
		},
		{
			name: "banned caller refused", user: userA, typ: rtapi.ChannelJoin_GROUP, target: guildID, want: 7,
			tweak: func(e *testEnv) { e.mod.banned[gameDefault+"/"+userA] = true },
		},
		{
			name: "mute in another game does not refuse", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_01",
			tweak: func(e *testEnv) { e.mod.muted[gameOther+"/"+userA] = true },
		},
		{
			name: "moderation failure is internal", user: userA, typ: rtapi.ChannelJoin_ROOM, target: "zone.cuvara.map_01", want: 13,
			tweak: func(e *testEnv) { e.mod.err = errors.New("db down") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tweaks []func(*testEnv)
			if tt.tweak != nil {
				tweaks = append(tweaks, tt.tweak)
			}
			e := newEnv(t, tweaks...)
			in := joinEnv(tt.typ, tt.target)
			out, err := e.join(ctxFor(tt.user, tt.game), in)
			wantCode(t, err, tt.want)
			if tt.want != 0 {
				if out != nil {
					t.Errorf("refused join returned an envelope: %v", out)
				}
				if err != nil && strings.Contains(err.Error(), "secret") {
					t.Errorf("internal detail leaked to the client: %v", err)
				}
				return
			}
			if out.GetChannelJoin().GetTarget() != tt.target {
				t.Errorf("target = %q, want unchanged %q", out.GetChannelJoin().GetTarget(), tt.target)
			}
		})
	}
}

func TestInternalErrorsAreLoggedNotSent(t *testing.T) {
	e := newEnv(t, func(e *testEnv) { e.party.err = errors.New("db down: secret detail") })
	_, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "party.cuvara."+partyID))
	wantCode(t, err, 13)
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("client error leaks detail: %v", err)
	}
	if len(e.log.errors) != 1 || !strings.Contains(e.log.errors[0], "secret detail") {
		t.Errorf("logged errors = %v, want the cause logged once", e.log.errors)
	}
}

// ---------------------------------------------------------------------------
// Whisper join
// ---------------------------------------------------------------------------

func TestWhisperJoin(t *testing.T) {
	t.Run("rewrites target to the golden room and writes one record", func(t *testing.T) {
		e := newEnv(t)
		out, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		want := independentWhisperRoom(gameDefault, userA, userB)
		if got := out.GetChannelJoin().GetTarget(); got != want {
			t.Fatalf("target = %q, want %q", got, want)
		}
		if out.GetChannelJoin().GetType() != int32(rtapi.ChannelJoin_ROOM) {
			t.Errorf("type = %d, want ROOM", out.GetChannelJoin().GetType())
		}
		if out.GetCid() != "7" {
			t.Errorf("cid = %q, want 7 (kept)", out.GetCid())
		}
		if e.nk.writes != 1 {
			t.Fatalf("storage writes = %d, want 1", e.nk.writes)
		}
		channelID := "2..." + want
		o := e.nk.object(WhisperRoomCollection, channelID, "") // default game: bare collection name
		if o == nil {
			t.Fatalf("no %s record keyed %q", WhisperRoomCollection, channelID)
		}
		if o.GetPermissionRead() != 0 || o.GetPermissionWrite() != 0 || o.GetUserId() != "" {
			t.Errorf("record owner/permissions = %q %d/%d, want system 0/0", o.GetUserId(), o.GetPermissionRead(), o.GetPermissionWrite())
		}
		var rec struct{ Users []string }
		if err := json.Unmarshal([]byte(o.GetValue()), &rec); err != nil {
			t.Fatalf("record value: %v", err)
		}
		if len(rec.Users) != 2 || rec.Users[0] != userA || rec.Users[1] != userB {
			t.Errorf("users = %v, want [%s %s]", rec.Users, userA, userB)
		}
	})

	t.Run("both users get the same room and a second join writes nothing", func(t *testing.T) {
		e := newEnv(t)
		a, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		b, err := e.join(ctxFor(userB, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userA))
		wantCode(t, err, 0)
		if a.GetChannelJoin().GetTarget() != b.GetChannelJoin().GetTarget() {
			t.Errorf("rooms differ: %q vs %q", a.GetChannelJoin().GetTarget(), b.GetChannelJoin().GetTarget())
		}
		if e.nk.writes != 1 {
			t.Errorf("storage writes = %d, want 1", e.nk.writes)
		}
	})

	t.Run("same pair in two games gives two rooms and two records", func(t *testing.T) {
		e := newEnv(t)
		a, err := e.join(ctxFor(userA, gameDefault), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		b, err := e.join(ctxFor(userA, gameOther), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		if a.GetChannelJoin().GetTarget() == b.GetChannelJoin().GetTarget() {
			t.Fatalf("both games got room %q", a.GetChannelJoin().GetTarget())
		}
		if b.GetChannelJoin().GetTarget() != independentWhisperRoom(gameOther, userA, userB) {
			t.Errorf("game %s room = %q", gameOther, b.GetChannelJoin().GetTarget())
		}
		if e.nk.writes != 2 {
			t.Errorf("storage writes = %d, want 2", e.nk.writes)
		}
		// The non-default game's record lives in its scoped collection.
		if e.nk.object(gameOther+"."+WhisperRoomCollection, "2..."+b.GetChannelJoin().GetTarget(), "") == nil {
			t.Errorf("no record in %s.%s", gameOther, WhisperRoomCollection)
		}
	})

	t.Run("a version conflict is treated as already present", func(t *testing.T) {
		e := newEnv(t)
		room := independentWhisperRoom(gameDefault, userA, userB)
		// A concurrent join writes the record after this join's read and before its write.
		e.nk.beforeWrite = func(n *fakeNK) {
			n.beforeWrite = nil
			n.mu.Lock()
			n.objects[objKey(WhisperRoomCollection, "2..."+room, "")] = &api.StorageObject{
				Collection: WhisperRoomCollection, Key: "2..." + room, Value: `{"users":["` + userA + `","` + userB + `"]}`,
			}
			n.mu.Unlock()
		}
		out, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		if out.GetChannelJoin().GetTarget() != room {
			t.Errorf("target = %q, want %q", out.GetChannelJoin().GetTarget(), room)
		}
	})

	t.Run("a real write failure is internal", func(t *testing.T) {
		e := newEnv(t)
		e.nk.writeErr = errors.New("disk full")
		_, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 13)
	})

	refusals := []struct {
		name   string
		target string
		tweak  func(*testEnv)
		want   int
	}{
		{name: "unknown user", target: userGhost, want: 7},
		{name: "self", target: userA, want: 3},
		{name: "caller blocked target", target: userB, want: 7, tweak: func(e *testEnv) { e.block.blocked[gameDefault+"/"+userA+">"+userB] = true }},
		{name: "target blocked caller", target: userB, want: 7, tweak: func(e *testEnv) { e.block.blocked[gameDefault+"/"+userB+">"+userA] = true }},
		{name: "block reader failure", target: userB, want: 13, tweak: func(e *testEnv) { e.block.err = errors.New("db down") }},
		{name: "users lookup failure", target: userB, want: 13, tweak: func(e *testEnv) { e.nk.usersErr = errors.New("db down") }},
		{name: "muted caller", target: userB, want: 7, tweak: func(e *testEnv) { e.mod.muted[gameDefault+"/"+userA] = true }},
	}
	for _, tt := range refusals {
		t.Run("refused: "+tt.name, func(t *testing.T) {
			e := newEnv(t)
			if tt.tweak != nil {
				tt.tweak(e)
			}
			out, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+tt.target))
			wantCode(t, err, tt.want)
			if out != nil {
				t.Errorf("refused whisper returned an envelope")
			}
			if e.nk.writes != 0 {
				t.Errorf("storage writes = %d, want 0 for a refused whisper", e.nk.writes)
			}
		})
	}

	t.Run("a block in another game does not refuse", func(t *testing.T) {
		e := newEnv(t, func(e *testEnv) { e.block.blocked[gameOther+"/"+userA+">"+userB] = true })
		_, err := e.join(ctxFor(userA, gameDefault), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
	})

	t.Run("nil block reader skips the block check", func(t *testing.T) {
		e := newEnv(t, func(e *testEnv) { e.deps.Blocks = nil })
		_, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
	})
}

func TestWhisperRoomNameGolden(t *testing.T) {
	// Computed independently of the implementation with SHA-256 over the
	// documented input, lower id first.
	sum := sha256.Sum256([]byte("cuvara|" + userA + "|" + userB))
	want := "w." + hex.EncodeToString(sum[:])[:40]
	if got := WhisperRoomName("cuvara", userB, userA); got != want {
		t.Errorf("WhisperRoomName = %q, want %q (order independent)", got, want)
	}
	if len(want) != 42 {
		t.Errorf("room name length = %d, want 42", len(want))
	}
	if WhisperRoomName("cuvara", userA, userB) == WhisperRoomName("example1", userA, userB) {
		t.Error("game must be part of the hash")
	}
}

func TestParseWhisperTarget(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"whisper." + userB, userB, true},
		{"whisper.", "", false},
		{"whisper.not-a-uuid", "", false},
		{"whisper." + strings.ToUpper(guildID), "", false},
		{"whisper." + userB + "x", "", false},
		{"zone.cuvara.map_01", "", false},
		{"w.0123456789abcdef0123456789abcdef01234567", "", false},
	}
	for _, tt := range tests {
		got, ok := ParseWhisperTarget(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("ParseWhisperTarget(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

// ---------------------------------------------------------------------------
// Send
// ---------------------------------------------------------------------------

const zoneChannel = "2...zone.cuvara.map_01"

// zoneChannelFor is the zone channel id of a game, the one a session of that
// game may send to.
func zoneChannelFor(game string) string { return "2...zone." + game + ".map_01" }

func textContent(text string) string {
	b, _ := json.Marshal(map[string]string{"text": text})
	return string(b)
}

// sentContent returns the decoded rewritten content of a send envelope.
func sentContent(t *testing.T, out *rtapi.Envelope) map[string]string {
	t.Helper()
	var got map[string]string
	if err := json.Unmarshal([]byte(out.GetChannelMessageSend().GetContent()), &got); err != nil {
		t.Fatalf("rewritten content is not a JSON string map: %v", err)
	}
	return got
}

func TestSendModeration(t *testing.T) {
	tests := []struct {
		name  string
		tweak func(*testEnv)
		want  int
	}{
		{name: "clean user sends"},
		{name: "muted refused", want: 7, tweak: func(e *testEnv) { e.mod.muted[gameDefault+"/"+userA] = true }},
		{name: "banned refused", want: 7, tweak: func(e *testEnv) { e.mod.banned[gameDefault+"/"+userA] = true }},
		{name: "muted and banned refused", want: 7, tweak: func(e *testEnv) {
			e.mod.muted[gameDefault+"/"+userA] = true
			e.mod.banned[gameDefault+"/"+userA] = true
		}},
		{name: "other user muted does not matter", tweak: func(e *testEnv) { e.mod.muted[gameDefault+"/"+userB] = true }},
		{name: "moderation failure is internal", want: 13, tweak: func(e *testEnv) { e.mod.err = errors.New("db down") }},
		{name: "nil moderation sends", tweak: func(e *testEnv) { e.deps.Moderation = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tweaks []func(*testEnv)
			if tt.tweak != nil {
				tweaks = append(tweaks, tt.tweak)
			}
			e := newEnv(t, tweaks...)
			_, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hello")))
			wantCode(t, err, tt.want)
		})
	}
}

func TestSendMuteChecksBeforeRateLimit(t *testing.T) {
	// A muted user must be refused as muted, and must not spend a token.
	e := newEnv(t, func(e *testEnv) { e.mod.muted[gameDefault+"/"+userA] = true })
	for i := 0; i < 10; i++ {
		_, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("x")))
		if !errors.Is(err, ErrChatMuted) {
			t.Fatalf("send %d error = %v, want ErrChatMuted", i, err)
		}
	}
}

func TestSendRateLimit(t *testing.T) {
	t.Run("burst of five then refused at one instant", func(t *testing.T) {
		e := newEnv(t)
		for i := 1; i <= 5; i++ {
			if _, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi"))); err != nil {
				t.Fatalf("message %d refused: %v", i, err)
			}
		}
		_, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi")))
		wantCode(t, err, 8)
		if !errors.Is(err, ErrChatRateLimited) {
			t.Errorf("error = %v, want ErrChatRateLimited", err)
		}
	})

	t.Run("refills one token per second", func(t *testing.T) {
		e := newEnv(t)
		for i := 0; i < 5; i++ {
			if _, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi"))); err != nil {
				t.Fatalf("message %d refused: %v", i+1, err)
			}
		}
		e.clock.Advance(500 * time.Millisecond)
		_, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi")))
		wantCode(t, err, 8)
		e.clock.Advance(500 * time.Millisecond) // one second in total
		if _, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi"))); err != nil {
			t.Fatalf("send after 1 s refused: %v", err)
		}
		_, err = e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi")))
		wantCode(t, err, 8) // the single refilled token is spent
		e.clock.Advance(10 * time.Second)
		for i := 0; i < 5; i++ { // the bucket never refills past the burst
			if _, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi"))); err != nil {
				t.Fatalf("refilled message %d refused: %v", i+1, err)
			}
		}
		_, err = e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi")))
		wantCode(t, err, 8)
	})

	t.Run("buckets are per user", func(t *testing.T) {
		e := newEnv(t)
		for i := 0; i < 5; i++ {
			if _, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, textContent("hi"))); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.send(ctxFor(userB, ""), sendEnv(zoneChannel, textContent("hi"))); err != nil {
			t.Errorf("user B refused because user A spent a bucket: %v", err)
		}
	})

	t.Run("buckets are per game", func(t *testing.T) {
		e := newEnv(t)
		for i := 0; i < 5; i++ {
			if _, err := e.send(ctxFor(userA, gameDefault), sendEnv(zoneChannel, textContent("hi"))); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.send(ctxFor(userA, gameOther), sendEnv(zoneChannelFor(gameOther), textContent("hi"))); err != nil {
			t.Errorf("same user in another game refused: %v", err)
		}
	})

	t.Run("invalid messages spend a token", func(t *testing.T) {
		// The limiter runs before the shape check (ADR-37 order), so a flood of
		// malformed sends is rate limited too.
		e := newEnv(t)
		for i := 0; i < 5; i++ {
			_, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, "garbage"))
			wantCode(t, err, 3)
		}
		_, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, "garbage"))
		wantCode(t, err, 8)
	})
}

func TestSendFilterAndRewrite(t *testing.T) {
	tests := []struct {
		name     string
		game     string
		text     string
		wantText string
	}{
		{name: "clean text unchanged", text: "hello there", wantText: "hello there"},
		{name: "word replaced by stars", text: "what the hell", wantText: "what the ****"},
		{name: "case folded", text: "DAMN it", wantText: "**** it"},
		{name: "whole words only", text: "shell and class", wantText: "shell and class"},
		{name: "length kept for astral rune", text: "\U0001F600 ass", wantText: "\U0001F600 ***"},
		{name: "non-default game uses the default list", game: gameOther, text: "oh shit", wantText: "oh ****"},
		{name: "html characters not escaped", text: "a<b & c", wantText: "a<b & c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			game := tt.game
			if game == "" {
				game = gameDefault
			}
			channel := zoneChannelFor(game)
			out, err := e.send(ctxFor(userA, tt.game), sendEnv(channel, textContent(tt.text)))
			wantCode(t, err, 0)
			got := sentContent(t, out)
			if got["text"] != tt.wantText {
				t.Errorf("text = %q, want %q", got["text"], tt.wantText)
			}
			if got["game"] != game {
				t.Errorf("game = %q, want session game %q", got["game"], game)
			}
			if len(got) != 2 {
				t.Errorf("content has extra members: %v", got)
			}
			if out.GetChannelMessageSend().GetChannelId() != channel {
				t.Errorf("channel id = %q, want unchanged", out.GetChannelMessageSend().GetChannelId())
			}
			if out.GetCid() != "8" {
				t.Errorf("cid = %q, want 8 (kept)", out.GetCid())
			}
		})
	}

	t.Run("filter list per game", func(t *testing.T) {
		e := newEnv(t, func(e *testEnv) {
			e.deps.Filter = NewFilter(WordList{gameOther: {"potato"}})
		})
		out, err := e.send(ctxFor(userA, gameOther), sendEnv(zoneChannelFor(gameOther), textContent("potato hell")))
		wantCode(t, err, 0)
		if got := sentContent(t, out)["text"]; got != "****** hell" {
			t.Errorf("text = %q, want only the game's own list applied", got)
		}
	})

	t.Run("the client game field is never trusted", func(t *testing.T) {
		e := newEnv(t)
		_, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, `{"text":"hi","game":"example1"}`))
		wantCode(t, err, 3) // an extra member is refused outright
	})
}

func TestSendLengthAndShape(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
	}{
		{name: "200 units allowed", content: textContent(strings.Repeat("a", 200))},
		{name: "201 units refused", content: textContent(strings.Repeat("a", 201)), want: 3},
		{name: "100 astral runes are 200 units", content: textContent(strings.Repeat("\U0001F600", 100))},
		{name: "101 astral runes are 202 units", content: textContent(strings.Repeat("\U0001F600", 101)), want: 3},
		{name: "blank text refused", content: textContent("   "), want: 3},
		{name: "empty content", content: "", want: 3},
		{name: "not JSON", content: "hello", want: 3},
		{name: "JSON string", content: `"hello"`, want: 3},
		{name: "JSON array", content: `["hello"]`, want: 3},
		{name: "JSON null", content: `null`, want: 3},
		{name: "empty object", content: `{}`, want: 3},
		{name: "text is a number", content: `{"text":5}`, want: 3},
		{name: "text is null", content: `{"text":null}`, want: 3},
		{name: "extra member", content: `{"text":"hi","x":1}`, want: 3},
		{name: "wrong member", content: `{"message":"hi"}`, want: 3},
		{name: "trailing data", content: `{"text":"hi"} {"text":"again"}`, want: 3},
		{name: "trailing garbage", content: `{"text":"hi"}x`, want: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			out, err := e.send(ctxFor(userA, ""), sendEnv(zoneChannel, tt.content))
			wantCode(t, err, tt.want)
			if tt.want != 0 && out != nil {
				t.Error("refused send returned an envelope")
			}
		})
	}
}

func TestSendWithoutUserIDPassesThrough(t *testing.T) {
	e := newEnv(t, func(e *testEnv) { e.mod.muted[gameDefault+"/"+userA] = true })
	in := sendEnv(zoneChannel, `{"text":"system message","kind":"guild_event"}`)
	out, err := e.send(ctxFor("", ""), in)
	wantCode(t, err, 0)
	if out != in {
		t.Error("a send with no user id must be returned unchanged")
	}
	if e.mod.calls != 0 {
		t.Error("moderation must not be consulted for a send with no user id")
	}
}

func TestSendNilEnvelopeMember(t *testing.T) {
	e := newEnv(t)
	_, err := e.send(ctxFor(userA, ""), &rtapi.Envelope{})
	wantCode(t, err, 3)
}

// TestSendRechecksChannel covers the send-time channel authorization: the join
// check is not enough, because a user keeps the channel presence after leaving
// the party or the guild or after a block.
func TestSendRechecksChannel(t *testing.T) {
	partyChannel := "2...party.cuvara." + partyID
	guildChannel := "3." + guildID + ".."
	whisperChannel := "2..." + independentWhisperRoom(gameDefault, userA, userB)

	// joinWhisper creates the whisper_room record the way a client would.
	joinWhisper := func(t *testing.T, e *testEnv) {
		t.Helper()
		out, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		if got := "2..." + out.GetChannelJoin().GetTarget(); got != whisperChannel {
			t.Fatalf("whisper channel = %q, want %q", got, whisperChannel)
		}
	}

	tests := []struct {
		name    string
		user    string
		game    string
		channel string
		setup   func(*testing.T, *testEnv) // runs after the join, before the send
		tweak   func(*testEnv)
		want    int
	}{
		{name: "party member sends", user: userA, channel: partyChannel},
		{name: "party non-member refused", user: userC, channel: partyChannel, want: 7},
		{
			name: "party member who left is refused", user: userA, channel: partyChannel, want: 7,
			setup: func(_ *testing.T, e *testEnv) { e.party.members[gameDefault+"/"+partyID] = []string{userB} },
		},
		{name: "party room of another game refused", user: userA, channel: "2...party.example1." + partyID, want: 7},
		{name: "party room with no reader refused", user: userA, channel: partyChannel, want: 7, tweak: func(e *testEnv) { e.deps.Parties = nil }},
		{
			name: "party reader failure is internal", user: userA, channel: partyChannel, want: 13,
			setup: func(_ *testing.T, e *testEnv) { e.party.err = errors.New("db down") },
		},
		{name: "zone of another game refused", user: userA, channel: "2...zone.example1.map_01", want: 7},
		{
			name: "unknown map refused when catalog set", user: userA, channel: "2...zone.cuvara.map_99", want: 7,
			tweak: func(e *testEnv) { e.deps.Maps = fakeMaps{"cuvara/map_01": true} },
		},
		{name: "guild member sends", user: userA, channel: guildChannel},
		{
			name: "guild member who left is refused", user: userA, channel: guildChannel, want: 7,
			setup: func(_ *testing.T, e *testEnv) { e.guild.members[guildID] = nil },
		},
		{name: "guild non-member refused", user: userB, channel: guildChannel, want: 7},
		{name: "guild of another game refused", user: userA, channel: "3." + otherGuildID + "..", want: 7},
		{name: "guild of another game refused in that game too", user: userA, game: gameOther, channel: guildChannel, want: 7},
		{name: "guild with no reader refused", user: userA, channel: guildChannel, want: 7, tweak: func(e *testEnv) { e.deps.Guilds = nil }},
		{name: "unknown guild refused", user: userA, channel: "3.cccccccc-cccc-4ccc-8ccc-cccccccccccc..", want: 7},
		{name: "guild id with trailing parts refused", user: userA, channel: "3." + guildID + ".x.y", want: 7},
		{name: "whisper member sends", user: userA, channel: whisperChannel, setup: joinWhisper},
		{name: "whisper partner sends", user: userB, channel: whisperChannel, setup: joinWhisper},
		{name: "whisper third user refused", user: userC, channel: whisperChannel, setup: joinWhisper, want: 7},
		{name: "whisper room with no record refused", user: userA, channel: whisperChannel, want: 7},
		{name: "whisper room of another game refused", user: userA, game: gameOther, channel: whisperChannel, setup: joinWhisper, want: 7},
		{
			name: "whisper refused after the caller blocked the partner", user: userA, channel: whisperChannel, want: 7,
			setup: func(t *testing.T, e *testEnv) {
				joinWhisper(t, e)
				e.block.blocked[gameDefault+"/"+userA+">"+userB] = true
			},
		},
		{
			name: "whisper refused after the partner blocked the caller", user: userA, channel: whisperChannel, want: 7,
			setup: func(t *testing.T, e *testEnv) {
				joinWhisper(t, e)
				e.block.blocked[gameDefault+"/"+userB+">"+userA] = true
			},
		},
		{
			name: "whisper refused for the partner after the caller blocked them", user: userB, channel: whisperChannel, want: 7,
			setup: func(t *testing.T, e *testEnv) {
				joinWhisper(t, e)
				e.block.blocked[gameDefault+"/"+userA+">"+userB] = true
			},
		},
		{
			name: "block in another game does not matter", user: userA, channel: whisperChannel,
			setup: func(t *testing.T, e *testEnv) {
				joinWhisper(t, e)
				e.block.blocked[gameOther+"/"+userA+">"+userB] = true
			},
		},
		{
			name: "whisper with no block reader sends", user: userA, channel: whisperChannel,
			setup: func(t *testing.T, e *testEnv) {
				joinWhisper(t, e)
				e.block.blocked[gameDefault+"/"+userA+">"+userB] = true
			},
			tweak: func(e *testEnv) { e.deps.Blocks = nil },
		},
		{
			name: "whisper record failure is internal", user: userA, channel: whisperChannel, want: 13,
			setup: func(t *testing.T, e *testEnv) {
				joinWhisper(t, e)
				e.nk.storageErr = errors.New("db down")
			},
		},
		{
			name: "block reader failure is internal", user: userA, channel: whisperChannel, want: 13,
			setup: func(t *testing.T, e *testEnv) {
				joinWhisper(t, e)
				e.block.err = errors.New("db down")
			},
		},
		{name: "direct message id refused", user: userA, channel: "4." + userA + "." + userB + ".", want: 7},
		{name: "undecodable: empty", user: userA, channel: "", want: 7},
		{name: "undecodable: no dots", user: userA, channel: "zone", want: 7},
		{name: "undecodable: bad mode", user: userA, channel: "x...zone.cuvara.map_01", want: 7},
		{name: "undecodable: too few parts", user: userA, channel: "2..zone.cuvara.map_01", want: 7},
		{name: "unknown mode refused", user: userA, channel: "5...zone.cuvara.map_01", want: 7},
		{name: "room with a subject refused", user: userA, channel: "2." + userA + "..zone.cuvara.map_01", want: 7},
		{name: "unknown room name refused", user: userA, channel: "2...lobby", want: 7},
		{name: "raw w. room with no record refused", user: userA, channel: "2...w.0123456789abcdef0123456789abcdef01234567", want: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tweaks []func(*testEnv)
			if tt.tweak != nil {
				tweaks = append(tweaks, tt.tweak)
			}
			e := newEnv(t, tweaks...)
			if tt.setup != nil {
				tt.setup(t, e)
			}
			out, err := e.send(ctxFor(tt.user, tt.game), sendEnv(tt.channel, textContent("hello")))
			wantCode(t, err, tt.want)
			if tt.want != 0 {
				if out != nil {
					t.Error("refused send returned an envelope")
				}
				return
			}
			if got := out.GetChannelMessageSend().GetChannelId(); got != tt.channel {
				t.Errorf("channel id = %q, want %q (unchanged)", got, tt.channel)
			}
		})
	}

	t.Run("refusal is ErrChatDenied for a structural problem too", func(t *testing.T) {
		e := newEnv(t)
		for _, channel := range []string{"", "zone", "2...lobby", "4." + userA + "." + userB + "."} {
			if _, err := e.send(ctxFor(userA, ""), sendEnv(channel, textContent("hi"))); !errors.Is(err, ErrChatDenied) {
				t.Errorf("channel %q: error = %v, want ErrChatDenied", channel, err)
			}
		}
	})

	t.Run("leave after join: member sends, then is refused", func(t *testing.T) {
		e := newEnv(t)
		_, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "party.cuvara."+partyID))
		wantCode(t, err, 0)
		_, err = e.send(ctxFor(userA, ""), sendEnv(partyChannel, textContent("before")))
		wantCode(t, err, 0)
		e.party.members[gameDefault+"/"+partyID] = []string{userB}
		_, err = e.send(ctxFor(userA, ""), sendEnv(partyChannel, textContent("after")))
		wantCode(t, err, 7)
		if !errors.Is(err, ErrChatDenied) {
			t.Errorf("error = %v, want ErrChatDenied", err)
		}
	})

	t.Run("guild leave after join: member sends, then is refused", func(t *testing.T) {
		e := newEnv(t)
		_, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_GROUP, guildID))
		wantCode(t, err, 0)
		_, err = e.send(ctxFor(userA, ""), sendEnv(guildChannel, textContent("before")))
		wantCode(t, err, 0)
		e.guild.members[guildID] = nil
		_, err = e.send(ctxFor(userA, ""), sendEnv(guildChannel, textContent("after")))
		wantCode(t, err, 7)
	})

	t.Run("whisper block after join: sends, then is refused both ways", func(t *testing.T) {
		e := newEnv(t)
		joinWhisper(t, e)
		for _, user := range []string{userA, userB} {
			if _, err := e.send(ctxFor(user, ""), sendEnv(whisperChannel, textContent("before"))); err != nil {
				t.Fatalf("send by %s before the block: %v", user, err)
			}
		}
		e.block.blocked[gameDefault+"/"+userB+">"+userA] = true
		for _, user := range []string{userA, userB} {
			_, err := e.send(ctxFor(user, ""), sendEnv(whisperChannel, textContent("after")))
			wantCode(t, err, 7)
		}
	})

	t.Run("whisper block after join also refuses the history read", func(t *testing.T) {
		e := newEnv(t)
		joinWhisper(t, e)
		if _, err := e.history(ctxFor(userA, ""), whisperChannel); err != nil {
			t.Fatalf("history before the block: %v", err)
		}
		e.block.blocked[gameDefault+"/"+userA+">"+userB] = true
		for _, user := range []string{userA, userB} {
			_, err := e.history(ctxFor(user, ""), whisperChannel)
			wantCode(t, err, 7)
		}
	})

	t.Run("send with no user id still passes through on an unauthorized channel", func(t *testing.T) {
		e := newEnv(t)
		in := sendEnv("4."+userA+"."+userB+".", `{"text":"system"}`)
		out, err := e.send(ctxFor("", ""), in)
		wantCode(t, err, 0)
		if out != in {
			t.Error("a send with no user id must be returned unchanged")
		}
	})

	t.Run("muted caller is refused as muted before the channel check", func(t *testing.T) {
		e := newEnv(t, func(e *testEnv) { e.mod.muted[gameDefault+"/"+userC] = true })
		_, err := e.send(ctxFor(userC, ""), sendEnv(partyChannel, textContent("x"))) // C is no party member
		if !errors.Is(err, ErrChatMuted) {
			t.Errorf("error = %v, want ErrChatMuted", err)
		}
	})
}

// TestSendRefusedChannelSpendsNoToken fixes the documented order: the channel
// check runs before the rate limit, so a refused send costs no token.
func TestSendRefusedChannelSpendsNoToken(t *testing.T) {
	e := newEnv(t)
	partyChannel := "2...party.cuvara." + partyID
	for i := 0; i < 20; i++ {
		_, err := e.send(ctxFor(userC, ""), sendEnv(partyChannel, textContent("hi"))) // C is no member
		if !errors.Is(err, ErrChatDenied) {
			t.Fatalf("send %d error = %v, want ErrChatDenied", i, err)
		}
	}
	for i := 1; i <= ChatSendBurst; i++ {
		if _, err := e.send(ctxFor(userC, ""), sendEnv(zoneChannel, textContent("hi"))); err != nil {
			t.Fatalf("authorized send %d refused after refused ones: %v", i, err)
		}
	}
	_, err := e.send(ctxFor(userC, ""), sendEnv(zoneChannel, textContent("hi")))
	wantCode(t, err, 8)
}

// ---------------------------------------------------------------------------
// After send (whisper notification)
// ---------------------------------------------------------------------------

func (e *testEnv) after(ctx context.Context, channelID string) error {
	return e.h.AfterChannelMessageSend(ctx, e.log, nil, e.nk, nil, sendEnv(channelID, `{"text":"secret words","game":"cuvara"}`))
}

func TestAfterChannelMessageSend(t *testing.T) {
	joinWhisperRoom := func(t *testing.T, e *testEnv, game string) string {
		t.Helper()
		out, err := e.join(ctxFor(userA, game), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		return "2..." + out.GetChannelJoin().GetTarget()
	}

	t.Run("whisper send notifies the other user once, non-persistent, no text", func(t *testing.T) {
		e := newEnv(t)
		channel := joinWhisperRoom(t, e, "")
		if err := e.after(ctxFor(userA, ""), channel); err != nil {
			t.Fatalf("after hook: %v", err)
		}
		if len(e.nk.notes) != 1 {
			t.Fatalf("notifications = %d, want exactly 1", len(e.nk.notes))
		}
		n := e.nk.notes[0]
		if n.UserID != userB {
			t.Errorf("notified %q, want the other user %q", n.UserID, userB)
		}
		if n.Persistent {
			t.Error("notification must be non-persistent")
		}
		if n.Subject != WhisperNotificationSubject || n.Code != WhisperNotificationCode || n.Sender != "" {
			t.Errorf("subject/code/sender = %q/%d/%q", n.Subject, n.Code, n.Sender)
		}
		want := map[string]interface{}{"game": gameDefault, "kind": "whisper", "from": userA}
		if len(n.Content) != len(want) {
			t.Errorf("content = %v, want exactly %v", n.Content, want)
		}
		for k, v := range want {
			if n.Content[k] != v {
				t.Errorf("content[%q] = %v, want %v", k, n.Content[k], v)
			}
		}
		for k, v := range n.Content {
			if s, ok := v.(string); ok && strings.Contains(s, "secret words") {
				t.Errorf("content[%q] carries message text", k)
			}
		}
	})

	t.Run("the other direction notifies user A", func(t *testing.T) {
		e := newEnv(t)
		channel := joinWhisperRoom(t, e, "")
		if err := e.after(ctxFor(userB, ""), channel); err != nil {
			t.Fatal(err)
		}
		if len(e.nk.notes) != 1 || e.nk.notes[0].UserID != userA || e.nk.notes[0].Content["from"] != userB {
			t.Errorf("notes = %+v", e.nk.notes)
		}
	})

	t.Run("a non-default game is named in the content", func(t *testing.T) {
		e := newEnv(t)
		channel := joinWhisperRoom(t, e, gameOther)
		if err := e.after(ctxFor(userA, gameOther), channel); err != nil {
			t.Fatal(err)
		}
		if len(e.nk.notes) != 1 || e.nk.notes[0].Content["game"] != gameOther {
			t.Errorf("notes = %+v", e.nk.notes)
		}
	})

	t.Run("a sender who is not in the room notifies nobody", func(t *testing.T) {
		e := newEnv(t)
		channel := joinWhisperRoom(t, e, "")
		if err := e.after(ctxFor(userC, ""), channel); err != nil {
			t.Fatal(err)
		}
		if len(e.nk.notes) != 0 {
			t.Errorf("notes = %+v, want none", e.nk.notes)
		}
	})

	t.Run("a send to a zone or guild channel notifies nobody and reads nothing", func(t *testing.T) {
		e := newEnv(t)
		e.nk.storageErr = errors.New("must not be read")
		for _, ch := range []string{zoneChannel, "2...party.cuvara." + partyID, "3." + guildID + "..", "garbage"} {
			if err := e.after(ctxFor(userA, ""), ch); err != nil {
				t.Errorf("channel %q: %v", ch, err)
			}
		}
		if len(e.nk.notes) != 0 {
			t.Errorf("notes = %+v, want none", e.nk.notes)
		}
	})

	t.Run("a w room with no record notifies nobody", func(t *testing.T) {
		e := newEnv(t)
		if err := e.after(ctxFor(userA, ""), "2..."+independentWhisperRoom(gameDefault, userA, userB)); err != nil {
			t.Fatal(err)
		}
		if len(e.nk.notes) != 0 {
			t.Errorf("notes = %+v, want none", e.nk.notes)
		}
	})

	t.Run("a server-side send has no user and notifies nobody", func(t *testing.T) {
		e := newEnv(t)
		channel := joinWhisperRoom(t, e, "")
		if err := e.after(ctxFor("", ""), channel); err != nil {
			t.Fatal(err)
		}
		if len(e.nk.notes) != 0 {
			t.Errorf("notes = %+v, want none", e.nk.notes)
		}
	})

	t.Run("a notification failure is returned without detail", func(t *testing.T) {
		e := newEnv(t)
		channel := joinWhisperRoom(t, e, "")
		e.nk.notifyErr = errors.New("socket closed: secret detail")
		err := e.after(ctxFor(userA, ""), channel)
		wantCode(t, err, 13)
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("detail leaked: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------

func TestBeforeChannelMessageUpdateTurnsEditsOff(t *testing.T) {
	e := newEnv(t)
	in := &rtapi.Envelope{Message: &rtapi.Envelope_ChannelMessageUpdate{ChannelMessageUpdate: &rtapi.ChannelMessageUpdate{ChannelId: zoneChannel, MessageId: "m", Content: `{"text":"x"}`}}}
	out, err := e.h.BeforeChannelMessageUpdate(ctxFor(userA, ""), e.log, nil, e.nk, in)
	if out != nil || err != nil {
		t.Errorf("BeforeChannelMessageUpdate = %v, %v; want nil, nil", out, err)
	}
}

// ---------------------------------------------------------------------------
// History
// ---------------------------------------------------------------------------

func TestBeforeListChannelMessages(t *testing.T) {
	whisperChannel := "2..." + independentWhisperRoom(gameDefault, userA, userB)
	tests := []struct {
		name    string
		user    string
		game    string
		channel string
		tweak   func(*testEnv)
		want    int
	}{
		{name: "zone of the session game", user: userA, channel: "2...zone.cuvara.map_01"},
		{name: "zone of another game refused", user: userA, channel: "2...zone.example1.map_01", want: 7},
		{
			name: "unknown map refused when catalog set", user: userA, channel: "2...zone.cuvara.map_99", want: 7,
			tweak: func(e *testEnv) { e.deps.Maps = fakeMaps{"cuvara/map_01": true} },
		},
		{name: "party member", user: userA, channel: "2...party.cuvara." + partyID},
		{name: "party non-member refused", user: userC, channel: "2...party.cuvara." + partyID, want: 7},
		{name: "party room of another game refused", user: userA, channel: "2...party.example1." + partyID, want: 7},
		{name: "guild member", user: userA, channel: "3." + guildID + ".."},
		{name: "guild non-member refused", user: userB, channel: "3." + guildID + "..", want: 7},
		{name: "guild of another game refused", user: userA, channel: "3." + otherGuildID + "..", want: 7},
		{name: "guild with trailing parts refused", user: userA, channel: "3." + guildID + ".x.y", want: 3},
		{name: "direct message refused", user: userA, channel: "4." + userA + "." + userB + ".", want: 7},
		{name: "unknown mode refused", user: userA, channel: "5...zone.cuvara.map_01", want: 3},
		{name: "room with a subject refused", user: userA, channel: "2." + userA + "..zone.cuvara.map_01", want: 3},
		{name: "not decodable: empty", user: userA, channel: "", want: 3},
		{name: "not decodable: no dots", user: userA, channel: "zone", want: 3},
		{name: "not decodable: bad mode", user: userA, channel: "x...zone.cuvara.map_01", want: 3},
		{name: "not decodable: too few parts", user: userA, channel: "2..zone.cuvara.map_01", want: 3},
		{name: "unknown room name refused", user: userA, channel: "2...lobby", want: 3},
		{name: "whisper without a record refused", user: userA, channel: whisperChannel, want: 7},
		{name: "no user id refused", user: "", channel: "2...zone.cuvara.map_01", want: 7},
		{
			name: "muted caller refused like a join", user: userA, channel: "2...zone.cuvara.map_01", want: 7,
			tweak: func(e *testEnv) { e.mod.muted[gameDefault+"/"+userA] = true },
		},
		{
			name: "nil party reader refuses party history", user: userA, channel: "2...party.cuvara." + partyID, want: 7,
			tweak: func(e *testEnv) { e.deps.Parties = nil },
		},
		{
			name: "nil guild reader refuses guild history", user: userA, channel: "3." + guildID + "..", want: 7,
			tweak: func(e *testEnv) { e.deps.Guilds = nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tweaks []func(*testEnv)
			if tt.tweak != nil {
				tweaks = append(tweaks, tt.tweak)
			}
			e := newEnv(t, tweaks...)
			out, err := e.history(ctxFor(tt.user, tt.game), tt.channel)
			wantCode(t, err, tt.want)
			if tt.want == 0 && out.GetChannelId() != tt.channel {
				t.Errorf("request changed: %v", out)
			}
		})
	}

	// The history guard refuses exactly what a join would refuse: every room that
	// the join check refuses for a user is also refused as history.
	t.Run("history agrees with join", func(t *testing.T) {
		e := newEnv(t)
		for _, room := range []string{"zone.cuvara.map_01", "zone.example1.map_01", "party.cuvara." + partyID, "party.example1." + partyID} {
			for _, user := range []string{userA, userC} {
				_, joinErr := e.join(ctxFor(user, ""), joinEnv(rtapi.ChannelJoin_ROOM, room))
				_, histErr := e.history(ctxFor(user, ""), "2..."+room)
				if (joinErr == nil) != (histErr == nil) {
					t.Errorf("room %q user %s: join err %v, history err %v", room, user, joinErr, histErr)
				}
			}
		}
	})

	t.Run("whisper history: member allowed, third user and other game refused", func(t *testing.T) {
		e := newEnv(t)
		out, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "whisper."+userB))
		wantCode(t, err, 0)
		channel := "2..." + out.GetChannelJoin().GetTarget()
		for _, member := range []string{userA, userB} {
			if _, err := e.history(ctxFor(member, ""), channel); err != nil {
				t.Errorf("member %s refused: %v", member, err)
			}
		}
		_, err = e.history(ctxFor(userC, ""), channel)
		wantCode(t, err, 7)
		// The same pair in another game has no record there, so its client cannot read this room.
		_, err = e.history(ctxFor(userA, gameOther), channel)
		wantCode(t, err, 7)
	})

	t.Run("whisper record failure is internal", func(t *testing.T) {
		e := newEnv(t)
		e.nk.storageErr = errors.New("db down")
		_, err := e.history(ctxFor(userA, ""), "2..."+independentWhisperRoom(gameDefault, userA, userB))
		wantCode(t, err, 13)
	})
}

func TestDecodeChannelID(t *testing.T) {
	tests := []struct {
		id   string
		want channelID
		ok   bool
	}{
		{"2...zone.cuvara.map_01", channelID{mode: 2, label: "zone.cuvara.map_01"}, true},
		{"3." + guildID + "..", channelID{mode: 3, subject: guildID}, true},
		{"4." + userA + "." + userB + ".", channelID{mode: 4, subject: userA, subcontext: userB}, true},
		{"2.00000000-0000-0000-0000-000000000000.00000000-0000-0000-0000-000000000000.room", channelID{mode: 2, label: "room"}, true},
		{"", channelID{}, false},
		{"2", channelID{}, false},
		{"2..", channelID{}, false},
		{"2...", channelID{mode: 2}, true},
		{"x...a", channelID{}, false},
	}
	for _, tt := range tests {
		got, ok := decodeChannelID(tt.id)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("decodeChannelID(%q) = %+v, %v; want %+v, %v", tt.id, got, ok, tt.want, tt.ok)
		}
	}

	// The decode must agree with the forward direction the module offers.
	nk := newFakeNK()
	id, _ := nk.ChannelIdBuild(context.Background(), "", "w.abc", runtime.Room)
	if got, ok := decodeChannelID(id); !ok || got.mode != 2 || got.label != "w.abc" {
		t.Errorf("decode of built room id %q = %+v, %v", id, got, ok)
	}
}

// ---------------------------------------------------------------------------
// Moderation reader and start-up warning
// ---------------------------------------------------------------------------

func TestNilModerationWarnsOnce(t *testing.T) {
	t.Run("at Register when a logger is given", func(t *testing.T) {
		e := newEnv(t, func(e *testEnv) { e.deps.Moderation = nil })
		init := &fakeInitializer{}
		if err := Register(init, e.deps); err != nil {
			t.Fatal(err)
		}
		if len(e.log.warns) != 1 {
			t.Fatalf("warnings = %v, want exactly 1", e.log.warns)
		}
	})
	t.Run("at the first hook call otherwise, and only once", func(t *testing.T) {
		e := newEnv(t, func(e *testEnv) { e.deps.Moderation = nil; e.deps.Logger = nil })
		for i := 0; i < 3; i++ {
			if _, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "zone.cuvara.map_01")); err != nil {
				t.Fatal(err)
			}
		}
		if len(e.log.warns) != 1 {
			t.Fatalf("warnings = %v, want exactly 1", e.log.warns)
		}
	})
	t.Run("none when a reader is injected", func(t *testing.T) {
		e := newEnv(t)
		if err := Register(&fakeInitializer{}, e.deps); err != nil {
			t.Fatal(err)
		}
		if _, err := e.join(ctxFor(userA, ""), joinEnv(rtapi.ChannelJoin_ROOM, "zone.cuvara.map_01")); err != nil {
			t.Fatal(err)
		}
		if len(e.log.warns) != 0 {
			t.Fatalf("warnings = %v, want none", e.log.warns)
		}
	})
}

// ---------------------------------------------------------------------------
// New and Register
// ---------------------------------------------------------------------------

func TestNewValidatesDeps(t *testing.T) {
	if _, err := New(Deps{Limiter: NewSendLimiter()}); err == nil {
		t.Error("New without Filter succeeded")
	}
	if _, err := New(Deps{Filter: NewFilter(nil)}); err == nil {
		t.Error("New without Limiter succeeded")
	}
	h, err := New(Deps{Filter: NewFilter(nil), Limiter: NewSendLimiter()})
	if err != nil {
		t.Fatal(err)
	}
	if h.deps.Now == nil {
		t.Error("Now was not defaulted")
	}
}

func TestRegister(t *testing.T) {
	t.Run("registers exactly the expected ids", func(t *testing.T) {
		e := newEnv(t)
		init := &fakeInitializer{}
		if err := Register(init, e.deps); err != nil {
			t.Fatal(err)
		}
		wantBefore := []string{"ChannelJoin", "ChannelMessageSend", "ChannelMessageUpdate"}
		if strings.Join(init.before, ",") != strings.Join(wantBefore, ",") {
			t.Errorf("before = %v, want %v", init.before, wantBefore)
		}
		if strings.Join(init.after, ",") != "ChannelMessageSend" {
			t.Errorf("after = %v, want [ChannelMessageSend]", init.after)
		}
		if init.listBefore != 1 {
			t.Errorf("RegisterBeforeListChannelMessages calls = %d, want 1", init.listBefore)
		}
	})
	t.Run("missing filter fails and registers nothing", func(t *testing.T) {
		init := &fakeInitializer{}
		if err := Register(init, Deps{Limiter: NewSendLimiter()}); err == nil {
			t.Fatal("Register without Filter succeeded")
		}
		if len(init.before)+len(init.after)+init.listBefore != 0 {
			t.Error("registrations made despite the error")
		}
	})
	t.Run("a registration error is wrapped", func(t *testing.T) {
		e := newEnv(t)
		init := &fakeInitializer{failBeforeN: "ChannelMessageSend"}
		err := Register(init, e.deps)
		if err == nil || !strings.Contains(err.Error(), "registration refused") || !strings.Contains(err.Error(), "ChannelMessageSend") {
			t.Errorf("error = %v, want the cause and the id", err)
		}
	})
}

func TestKnownRtMessage(t *testing.T) {
	for _, id := range []string{"ChannelJoin", "ChannelMessageSend", "ChannelMessageUpdate", "ChannelMessageRemove", "MatchmakerAdd", "StatusFollow"} {
		if !knownRtMessage(id) {
			t.Errorf("knownRtMessage(%q) = false, want true", id)
		}
	}
	for _, id := range []string{"", "channeljoin", "ChannelJoins", "channel_join", "ListChannelMessages"} {
		if knownRtMessage(id) {
			t.Errorf("knownRtMessage(%q) = true, want false", id)
		}
	}
}

// ---------------------------------------------------------------------------
// SocialPartyReader
// ---------------------------------------------------------------------------

func TestSocialPartyReader(t *testing.T) {
	nk := newFakeNK()
	// A party record as package social writes it: system-owned, bare collection
	// name for the default game, game-prefixed for another.
	put := func(collection string) {
		nk.objects[objKey(collection, partyID, "")] = &api.StorageObject{
			Collection: collection, Key: partyID,
			Value: `{"id":"` + partyID + `","leader_id":"` + userA + `","members":["` + userA + `","` + userB + `"]}`,
		}
	}
	put("party")
	r := SocialPartyReader()
	tests := []struct {
		name  string
		game  string
		user  string
		party string
		want  bool
	}{
		{"member", gameDefault, userA, partyID, true},
		{"second member", gameDefault, userB, partyID, true},
		{"non-member", gameDefault, userC, partyID, false},
		{"unknown party", gameDefault, userA, "ffffffffffffffffffffffffffffffff", false},
		{"party of another game", gameOther, userA, partyID, false},
	}
	for _, tt := range tests {
		got, err := r.IsPartyMember(context.Background(), nk, tt.game, tt.party, tt.user)
		if err != nil || got != tt.want {
			t.Errorf("%s: IsPartyMember = %v, %v; want %v, nil", tt.name, got, err, tt.want)
		}
	}
	nk.storageErr = errors.New("db down")
	if _, err := r.IsPartyMember(context.Background(), nk, gameDefault, partyID, userA); err == nil {
		t.Error("a storage failure must be an error, not a refusal")
	}
}
