package transfer

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/storage"
)

// --- doubles -----------------------------------------------------------------

// ttlIndex is a MemoryDungeonIndex that records the TTL of every claim and
// publish, so a test can see what a match deadline did to them.
type ttlIndex struct {
	*storage.MemoryDungeonIndex

	mu          sync.Mutex
	claimTTLs   []time.Duration
	publishTTLs []time.Duration
	publishKeys []string
	claims      int32
}

func newTTLIndex() *ttlIndex {
	return &ttlIndex{MemoryDungeonIndex: storage.NewMemoryDungeonIndex()}
}

func (x *ttlIndex) ClaimAllocation(ctx context.Context, partyID, holder string, ttl time.Duration) (bool, error) {
	atomic.AddInt32(&x.claims, 1)
	x.mu.Lock()
	x.claimTTLs = append(x.claimTTLs, ttl)
	x.mu.Unlock()
	return x.MemoryDungeonIndex.ClaimAllocation(ctx, partyID, holder, ttl)
}

func (x *ttlIndex) Publish(ctx context.Context, partyID, serverID string, ttl time.Duration) error {
	x.mu.Lock()
	x.publishTTLs = append(x.publishTTLs, ttl)
	x.publishKeys = append(x.publishKeys, partyID)
	x.mu.Unlock()
	return x.MemoryDungeonIndex.Publish(ctx, partyID, serverID, ttl)
}

// stubEntry is an EntryChecker with a fixed answer, for deadlines that a
// Unix-seconds expires_at cannot express.
type stubEntry struct {
	entry Entry
	err   error
}

func (s stubEntry) IsMember(context.Context, string, string, string) (bool, error) {
	return s.entry.Member, s.err
}

func (s stubEntry) CheckEntry(context.Context, string, string, string, string) (Entry, error) {
	return s.entry, s.err
}

func matchDeps(t *testing.T, reg *fakeRegistry, party PartyMembership, index storage.DungeonIndex) DungeonDeps {
	t.Helper()
	deps := testDeps(t, reg, nil)
	deps.Party = party
	deps.Index = index
	deps.Now = fixedClock
	return deps
}

// --- tests -------------------------------------------------------------------

func TestTwoMatchedUsersGetTheSameInstanceFromOneAllocation(t *testing.T) {
	// ADR-37 decision 5: the election that makes a party one instance makes a
	// match one instance, keyed by the full "m:<id>".
	fake := newFakeNakama(t)
	fake.addMatch(testMatchID, "cuvara", "dungeon_01", testNow.Add(2*time.Minute), "u1", "u2")
	reg := newFakeRegistry()
	reg.allocDelay = 50 * time.Millisecond // widen the window the race lives in
	index := newTTLIndex()
	deps := matchDeps(t, reg, newTestNakamaParty(t, fake, "testkey"), index)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	users := []string{"u1", "u2"}
	results := make([]AssignResult, len(users))
	errs := make([]error, len(users))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, u := range users {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			<-start
			results[i], errs[i] = AssignDungeon(ctx, u, "m:"+testMatchID, "dungeon_01", deps)
		}(i, u)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("%s: %v", users[i], err)
		}
	}
	if results[0].ServerAddr == "" || results[0].ServerAddr != results[1].ServerAddr {
		t.Fatalf("addresses %q and %q, want one shared address", results[0].ServerAddr, results[1].ServerAddr)
	}
	if got := atomic.LoadInt32(&reg.allocated); got != 1 {
		t.Fatalf("allocations = %d for one match, want 1", got)
	}
	if got := atomic.LoadInt32(&fake.partyCalls); got != 0 {
		t.Fatalf("party_get calls = %d for a match id, want 0", got)
	}

	// The index is keyed by the full party id, so the match instance can never
	// be found under the storage party id that happens to equal the bare id.
	index.mu.Lock()
	keys := append([]string(nil), index.publishKeys...)
	index.mu.Unlock()
	if len(keys) != 1 || keys[0] != "m:"+testMatchID {
		t.Fatalf("published keys = %v, want [m:%s]", keys, testMatchID)
	}
	if _, err := index.Lookup(context.Background(), testMatchID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("lookup under the bare id err = %v, want ErrNotFound", err)
	}
}

func TestMatchEntryRefusals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(f *fakeNakama)
		userID  string
		content string
		want    error
	}{
		{
			name: "non-member",
			setup: func(f *fakeNakama) {
				f.addMatch(testMatchID, "cuvara", "dungeon_01", testNow.Add(time.Minute), "u1", "u2")
			},
			userID:  "intruder",
			content: "dungeon_01",
			want:    ErrNotAPartyMember,
		},
		{
			name: "expired, code 9",
			setup: func(f *fakeNakama) {
				f.matchErr[testMatchID] = fakeRPCError{http.StatusBadRequest, `{"code":9,"message":"match expired"}`}
			},
			userID:  "u1",
			content: "dungeon_01",
			want:    ErrMatchExpired,
		},
		{
			name:    "expired, 200 with past expires_at",
			setup:   func(f *fakeNakama) { f.addMatch(testMatchID, "cuvara", "dungeon_01", testNow.Add(-time.Second), "u1") },
			userID:  "u1",
			content: "dungeon_01",
			want:    ErrMatchExpired,
		},
		{
			name:    "unknown match",
			setup:   func(*fakeNakama) {},
			userID:  "u1",
			content: "dungeon_01",
			want:    ErrPartyUnknown,
		},
		{
			name:    "content mismatch",
			setup:   func(f *fakeNakama) { f.addMatch(testMatchID, "cuvara", "dungeon_01", testNow.Add(time.Minute), "u1") },
			userID:  "u1",
			content: "dungeon_02",
			want:    ErrMatchContentMismatch,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeNakama(t)
			tt.setup(fake)
			reg := newFakeRegistry()
			index := newTTLIndex()
			deps := matchDeps(t, reg, newTestNakamaParty(t, fake, "testkey"), index)

			res, err := AssignDungeon(context.Background(), tt.userID, "m:"+testMatchID, tt.content, deps)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if errors.Is(tt.want, ErrMatchExpired) && !errors.Is(err, ErrPartyUnknown) {
				t.Fatalf("expired err = %v does not wrap ErrPartyUnknown", err)
			}
			if errors.Is(tt.want, ErrMatchContentMismatch) && !errors.Is(err, ErrNotAPartyMember) {
				t.Fatalf("mismatch err = %v does not wrap ErrNotAPartyMember", err)
			}
			if res.JoinToken != "" {
				t.Fatal("a refused entry minted a join token")
			}
			if got := atomic.LoadInt32(&reg.allocated); got != 0 {
				t.Fatalf("allocations = %d for a refused entry, want 0", got)
			}
			if got := atomic.LoadInt32(&index.claims); got != 0 {
				t.Fatalf("claims = %d for a refused entry, want 0", got)
			}
		})
	}
}

func TestMatchOutageIsNotARefusal(t *testing.T) {
	fake := newFakeNakama(t)
	fake.matchErr[testMatchID] = fakeRPCError{http.StatusInternalServerError, `{"code":13,"message":"internal error"}`}
	reg := newFakeRegistry()
	deps := matchDeps(t, reg, newTestNakamaParty(t, fake, "testkey"), newTTLIndex())

	_, err := AssignDungeon(context.Background(), "u1", "m:"+testMatchID, "dungeon_01", deps)
	if err == nil {
		t.Fatal("want an error")
	}
	if errors.Is(err, ErrPartyUnknown) || errors.Is(err, ErrNotAPartyMember) {
		t.Fatalf("an outage was reported as a client fault: %v", err)
	}
	if got := atomic.LoadInt32(&reg.allocated); got != 0 {
		t.Fatalf("allocations = %d, want 0", got)
	}
}

func TestMatchDeadlineBoundsOnlyTheInstanceTTL(t *testing.T) {
	// The deadline bounds the instance mapping, never the claim: a claim
	// shortened to the deadline could lapse during the winner's registration
	// wait and elect a second allocator (see
	// TestShortDeadlineSlowAllocationStillAllocatesOnce).
	tests := []struct {
		name         string
		deadline     time.Duration // from testNow
		wantClaim    time.Duration
		wantInstance time.Duration
	}{
		// The ADR-37 entry window is 120 s: shorter than the instance TTL.
		{name: "full entry window", deadline: 120 * time.Second, wantClaim: DefaultAllocationClaimTTL, wantInstance: 120 * time.Second},
		{name: "window shorter than the claim", deadline: 10 * time.Second, wantClaim: DefaultAllocationClaimTTL, wantInstance: 10 * time.Second},
		{name: "window under the floor", deadline: 300 * time.Millisecond, wantClaim: DefaultAllocationClaimTTL, wantInstance: time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := newFakeRegistry()
			index := newTTLIndex()
			party := stubEntry{entry: Entry{Member: true, Deadline: testNow.Add(tt.deadline)}}
			deps := matchDeps(t, reg, party, index)

			if _, err := AssignDungeon(context.Background(), "u1", "m:"+testMatchID, "dungeon_01", deps); err != nil {
				t.Fatalf("AssignDungeon: %v", err)
			}
			index.mu.Lock()
			defer index.mu.Unlock()
			if len(index.claimTTLs) != 1 || index.claimTTLs[0] != tt.wantClaim {
				t.Errorf("claim TTLs = %v, want [%v]", index.claimTTLs, tt.wantClaim)
			}
			if len(index.publishTTLs) != 1 || index.publishTTLs[0] != tt.wantInstance {
				t.Errorf("instance TTLs = %v, want [%v]", index.publishTTLs, tt.wantInstance)
			}
		})
	}
}

// clockedAllocator is a fakeRegistry whose AllocateDungeon models a slow
// registration wait: it moves the dungeon index's clock past the match
// deadline, then keeps the winner inside the call long enough for a losing
// member to poll the election several times.
type clockedAllocator struct {
	*fakeRegistry
	advance func(time.Duration)
	skew    time.Duration
	hold    time.Duration
}

func (c *clockedAllocator) AllocateDungeon(ctx context.Context, gameID, contentID string) (storage.ServerInfo, error) {
	c.advance(c.skew)
	time.Sleep(c.hold)
	return c.fakeRegistry.AllocateDungeon(ctx, gameID, contentID)
}

func TestShortDeadlineSlowAllocationStillAllocatesOnce(t *testing.T) {
	// Two seconds of entry window left, and an allocation whose registration
	// wait outlasts it. If the claim were bounded by the deadline it would
	// lapse mid-allocation and the polling member would allocate a second pod.
	var (
		clockMu sync.Mutex
		offset  time.Duration
	)
	index := newTTLIndex()
	index.SetClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return testNow.Add(offset)
	})
	reg := &clockedAllocator{
		fakeRegistry: newFakeRegistry(),
		advance: func(d time.Duration) {
			clockMu.Lock()
			offset += d
			clockMu.Unlock()
		},
		skew: 5 * time.Second,         // past the 2 s window and the 1 s floor
		hold: 4 * dungeonPollInterval, // the loser polls while the winner waits
	}
	party := stubEntry{entry: Entry{Member: true, Deadline: testNow.Add(2 * time.Second)}}
	deps := matchDeps(t, reg.fakeRegistry, party, index)
	deps.Registry = reg

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	users := []string{"u1", "u2"}
	results := make([]AssignResult, len(users))
	errs := make([]error, len(users))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, u := range users {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			<-start
			results[i], errs[i] = AssignDungeon(ctx, u, "m:"+testMatchID, "dungeon_01", deps)
		}(i, u)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("%s: %v", users[i], err)
		}
	}
	if got := atomic.LoadInt32(&reg.allocated); got != 1 {
		t.Fatalf("allocations = %d for one match, want 1", got)
	}
	if results[0].ServerAddr == "" || results[0].ServerAddr != results[1].ServerAddr {
		t.Fatalf("addresses %q and %q, want one shared address", results[0].ServerAddr, results[1].ServerAddr)
	}
}

func TestMatchDeadlineFromNakamaBoundsTheInstanceTTL(t *testing.T) {
	// End to end through match_get: expires_at 90 s out on the fixed clock.
	fake := newFakeNakama(t)
	fake.addMatch(testMatchID, "cuvara", "dungeon_01", testNow.Add(90*time.Second), "u1")
	reg := newFakeRegistry()
	index := newTTLIndex()
	deps := matchDeps(t, reg, newTestNakamaParty(t, fake, "testkey"), index)

	if _, err := AssignDungeon(context.Background(), "u1", "m:"+testMatchID, "dungeon_01", deps); err != nil {
		t.Fatalf("AssignDungeon: %v", err)
	}
	index.mu.Lock()
	defer index.mu.Unlock()
	if len(index.publishTTLs) != 1 || index.publishTTLs[0] != 90*time.Second {
		t.Fatalf("instance TTLs = %v, want [1m30s]", index.publishTTLs)
	}
	if len(index.claimTTLs) != 1 || index.claimTTLs[0] != DefaultAllocationClaimTTL {
		t.Fatalf("claim TTLs = %v, want [%v]", index.claimTTLs, DefaultAllocationClaimTTL)
	}
}

func TestAPassedDeadlineIsRefusedBeforeAnyClaim(t *testing.T) {
	// The membership answered with a deadline that has already passed on the
	// gateway's clock (for example a slow reply). No claim, no allocation.
	for _, d := range []time.Duration{0, -time.Second} {
		reg := newFakeRegistry()
		index := newTTLIndex()
		party := stubEntry{entry: Entry{Member: true, Deadline: testNow.Add(d)}}
		deps := matchDeps(t, reg, party, index)

		_, err := AssignDungeon(context.Background(), "u1", "m:"+testMatchID, "dungeon_01", deps)
		if !errors.Is(err, ErrMatchExpired) || !errors.Is(err, ErrPartyUnknown) {
			t.Fatalf("deadline %v: err = %v, want ErrMatchExpired", d, err)
		}
		if c, a := atomic.LoadInt32(&index.claims), atomic.LoadInt32(&reg.allocated); c != 0 || a != 0 {
			t.Fatalf("deadline %v: claims=%d allocations=%d, want 0 and 0", d, c, a)
		}
	}
}

func TestPartyFlowThroughNakamaIsUnchanged(t *testing.T) {
	// A storage party id through the real checker: party_get only, the default
	// TTLs, and the same one-instance-per-party election.
	fake := newFakeNakama(t)
	fake.parties["8f14e45f"] = []string{"u1", "u2"}
	reg := newFakeRegistry()
	index := newTTLIndex()
	deps := matchDeps(t, reg, newTestNakamaParty(t, fake, "testkey"), index)

	var addr string
	for _, u := range []string{"u1", "u2"} {
		res, err := AssignDungeon(context.Background(), u, "8f14e45f", "dungeon_01", deps)
		if err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		if addr == "" {
			addr = res.ServerAddr
		} else if res.ServerAddr != addr {
			t.Fatalf("%s got %s, first member got %s", u, res.ServerAddr, addr)
		}
	}
	if _, err := AssignDungeon(context.Background(), "intruder", "8f14e45f", "dungeon_01", deps); !errors.Is(err, ErrNotAPartyMember) {
		t.Fatalf("intruder err = %v, want ErrNotAPartyMember", err)
	}

	if got := atomic.LoadInt32(&fake.matchCalls); got != 0 {
		t.Fatalf("match_get calls = %d for a storage party, want 0", got)
	}
	if got := atomic.LoadInt32(&fake.partyCalls); got != 3 {
		t.Fatalf("party_get calls = %d, want 3", got)
	}
	if got := atomic.LoadInt32(&reg.allocated); got != 1 {
		t.Fatalf("allocations = %d, want 1", got)
	}
	index.mu.Lock()
	defer index.mu.Unlock()
	if len(index.claimTTLs) != 1 || index.claimTTLs[0] != DefaultAllocationClaimTTL {
		t.Fatalf("claim TTLs = %v, want [%v]", index.claimTTLs, DefaultAllocationClaimTTL)
	}
	if len(index.publishTTLs) != 1 || index.publishTTLs[0] != DefaultInstanceTTL {
		t.Fatalf("instance TTLs = %v, want [%v]", index.publishTTLs, DefaultInstanceTTL)
	}
}
