package friends

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

var testNow = time.Unix(1800000000, 0)

type operation func(context.Context, Store, string, string, string, time.Time) (MutationResponse, error)

func mustMutate(t *testing.T, f Store, op operation, game, a, b, state string) {
	t.Helper()
	result, err := op(context.Background(), f, game, a, b, testNow)
	if err != nil || result.UserID != b || result.State != state {
		t.Fatalf("mutation = %+v, %v; want %s", result, err, state)
	}
}
func assertPair(t *testing.T, f BlockReader, game, a, b, left, right string) {
	t.Helper()
	pair, err := readPair(context.Background(), f, game, a, b)
	if err != nil || pair[0].State != left || pair[1].State != right {
		t.Fatalf("pair = %+v, %v; want %s/%s", pair, err, left, right)
	}
	for _, e := range pair {
		if e.State != "" && e.Since != testNow.Unix() {
			t.Fatalf("since = %d", e.Since)
		}
	}
}

func TestFriendFlows(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *fakeStore)
	}{
		{"invite accept remove", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
			assertPair(t, f, "cuvara", alice, bob, StateInviteSent, StateInviteReceived)
			mustMutate(t, f, Accept, "cuvara", bob, alice, StateFriend)
			assertPair(t, f, "cuvara", alice, bob, StateFriend, StateFriend)
			if len(f.notifications) != 2 {
				t.Fatalf("notifications=%d", len(f.notifications))
			}
			for i, n := range f.notifications {
				code, kind, sender, recipient := NotificationFriendRequest, "friend_request", alice, bob
				if i == 1 {
					code, kind, sender, recipient = NotificationFriendAccepted, "friend_accepted", bob, alice
				}
				ids, _ := n.Content["ids"].([]string)
				if n.Code != code || n.Sender != sender || n.UserID != recipient || n.Persistent || len(n.Content) != 3 ||
					n.Content["game"] != "cuvara" || n.Content["kind"] != kind || len(ids) != 1 || ids[0] != sender {
					t.Fatalf("notification=%+v", n)
				}
			}
			mustMutate(t, f, Remove, "cuvara", alice, bob, "")
			assertPair(t, f, "cuvara", alice, bob, "", "")
		}},
		{"crossed invite auto accepts", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
			mustMutate(t, f, Add, "cuvara", bob, alice, StateFriend)
			assertPair(t, f, "cuvara", alice, bob, StateFriend, StateFriend)
			if len(f.notifications) != 2 || f.notifications[1].Code != NotificationFriendAccepted {
				t.Fatal("missing acceptance notification")
			}
		}},
		{"decline incoming", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
			mustMutate(t, f, Remove, "cuvara", bob, alice, "")
			assertPair(t, f, "cuvara", alice, bob, "", "")
		}},
		{"cancel outgoing", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
			mustMutate(t, f, Remove, "cuvara", alice, bob, "")
			assertPair(t, f, "cuvara", alice, bob, "", "")
		}},
		{"block deletes invitation", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
			mustMutate(t, f, Block, "cuvara", bob, alice, StateBlocked)
			assertPair(t, f, "cuvara", alice, bob, "", StateBlocked)
		}},
		{"block deletes friendship", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
			mustMutate(t, f, Accept, "cuvara", bob, alice, StateFriend)
			mustMutate(t, f, Block, "cuvara", alice, bob, StateBlocked)
			assertPair(t, f, "cuvara", alice, bob, StateBlocked, "")
		}},
		{"mutual block and remove preserves other block", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Block, "cuvara", alice, bob, StateBlocked)
			mustMutate(t, f, Block, "cuvara", bob, alice, StateBlocked)
			mustMutate(t, f, Remove, "cuvara", alice, bob, "")
			assertPair(t, f, "cuvara", alice, bob, "", StateBlocked)
			mustMutate(t, f, Remove, "cuvara", bob, alice, "")
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
		}},
		{"remove unblocks", func(t *testing.T, f *fakeStore) {
			mustMutate(t, f, Block, "cuvara", alice, bob, StateBlocked)
			mustMutate(t, f, Remove, "cuvara", alice, bob, "")
			blocked, err := Blocked(context.Background(), f, "cuvara", alice, bob)
			if err != nil || blocked {
				t.Fatalf("blocked=%v err=%v", blocked, err)
			}
			mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, newFake()) })
	}
}

func TestBlockedAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name, a, b string
		block      bool
		op         operation
		want       error
	}{
		{"self", alice, alice, false, Add, ErrSelf},
		{"empty target", alice, "", false, Add, ErrInvalidUserID},
		{"invalid target", alice, "not-a-uuid", false, Add, ErrInvalidUserID},
		{"invalid hex", alice, "00000000-0000-0000-0000-00000000000z", false, Add, ErrInvalidUserID},
		{"unknown", alice, "00000000-0000-0000-0000-000000000099", false, Add, ErrUserNotFound},
		{"no invite", alice, bob, false, Accept, ErrNoInvite},
		{"outgoing is not incoming", alice, bob, false, Accept, ErrNoInvite},
		{"blocker cannot invite", alice, bob, true, Add, ErrBlocked},
		{"blocked cannot invite", bob, alice, true, Add, ErrBlocked},
		{"blocker cannot accept", alice, bob, true, Accept, ErrBlocked},
		{"blocked cannot accept", bob, alice, true, Accept, ErrBlocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			if tc.block {
				mustMutate(t, f, Block, "cuvara", alice, bob, StateBlocked)
			}
			if tc.name == "outgoing is not incoming" {
				mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
			}
			before := f.updates
			_, err := tc.op(context.Background(), f, "cuvara", tc.a, tc.b, testNow)
			if !errors.Is(err, tc.want) || f.updates != before {
				t.Fatalf("error=%v updates=%d; want %v, %d", err, f.updates, tc.want, before)
			}
		})
	}
}

func TestIdempotency(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup []operation
		op    operation
		state string
	}{
		{"add invite", nil, Add, StateInviteSent},
		{"add friend", []operation{Add, func(ctx context.Context, f Store, g, a, b string, n time.Time) (MutationResponse, error) {
			return Accept(ctx, f, g, b, a, n)
		}}, Add, StateFriend},
		{"accept friend", []operation{func(ctx context.Context, f Store, g, a, b string, n time.Time) (MutationResponse, error) {
			return Add(ctx, f, g, b, a, n)
		}}, Accept, StateFriend},
		{"block", nil, Block, StateBlocked},
		{"remove absent", nil, Remove, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			for _, op := range tc.setup {
				if _, err := op(context.Background(), f, "cuvara", alice, bob, testNow); err != nil {
					t.Fatal(err)
				}
			}
			mustMutate(t, f, tc.op, "cuvara", alice, bob, tc.state)
			writes, notifications := f.updates, len(f.notifications)
			mustMutate(t, f, tc.op, "cuvara", alice, bob, tc.state)
			if f.updates != writes || len(f.notifications) != notifications {
				t.Fatal("idempotent operation wrote or notified")
			}
		})
	}
}

func TestRetriesAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*fakeStore)
		want      error
		attempts  int
	}{
		{"lost version retried", func(f *fakeStore) { f.conflicts = 1 }, nil, 2},
		{"retry exhaustion", func(f *fakeStore) { f.conflicts = maxWriteAttempts }, ErrFriendBusy, maxWriteAttempts},
		{"notification failure tolerated", func(f *fakeStore) { f.notifyErr = errors.New("offline") }, nil, 1},
		{"storage read failure", func(f *fakeStore) { f.readErr = errors.New("read details") }, ErrInternal, 0},
		{"storage write failure", func(f *fakeStore) { f.updateErr = errors.New("write details") }, ErrInternal, 1},
		{"users failure", func(f *fakeStore) { f.userErr = errors.New("user details") }, ErrInternal, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			tc.configure(f)
			_, err := Add(context.Background(), f, "cuvara", alice, bob, testNow)
			if err != nil {
				err = clientError(nil, err)
			}
			if !errors.Is(err, tc.want) || f.updates != tc.attempts {
				t.Fatalf("error=%v updates=%d; want %v/%d", err, f.updates, tc.want, tc.attempts)
			}
			if tc.want == nil {
				assertPair(t, f, "cuvara", alice, bob, StateInviteSent, StateInviteReceived)
			} else {
				assertPairAfterFailure(t, f, tc.name)
			}
		})
	}
}
func assertPairAfterFailure(t *testing.T, f *fakeStore, name string) {
	t.Helper()
	if len(f.objects) != 0 {
		t.Fatalf("%s partially wrote storage", name)
	}
}

func TestBlockedLookup(t *testing.T) {
	f := newFake()
	for _, game := range []string{"cuvara", "foo"} {
		blocked, err := Blocked(context.Background(), f, game, alice, bob)
		if err != nil || blocked {
			t.Fatalf("initial lookup=%v, %v", blocked, err)
		}
	}
	mustMutate(t, f, Block, "cuvara", alice, bob, StateBlocked)
	for _, tc := range []struct {
		game, a, b string
		want       bool
	}{
		{"cuvara", alice, bob, true}, {"cuvara", bob, alice, true}, {"foo", alice, bob, false},
	} {
		blocked, err := Blocked(context.Background(), f, tc.game, tc.a, tc.b)
		if err != nil || blocked != tc.want {
			t.Fatalf("lookup=%v, %v; want %v", blocked, err, tc.want)
		}
	}
	f.readErr = errors.New("storage unavailable")
	if _, err := Blocked(context.Background(), f, "cuvara", alice, bob); err == nil {
		t.Fatal("lookup swallowed storage error")
	}
}

func TestConcurrentCrossedInvites(t *testing.T) {
	f := newFake()
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, ids := range [][2]string{{alice, bob}, {bob, alice}} {
		wg.Add(1)
		go func(a, b string) {
			defer wg.Done()
			<-start
			_, err := Add(context.Background(), f, "cuvara", a, b, testNow)
			errs <- err
		}(ids[0], ids[1])
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	assertPair(t, f, "cuvara", alice, bob, StateFriend, StateFriend)
}

func TestFakeMultiUpdateAtomicity(t *testing.T) {
	f := newFake()
	mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
	pair, err := readPair(context.Background(), f, "cuvara", alice, bob)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = f.MultiUpdate(context.Background(), nil, []*runtime.StorageWrite{
		{Collection: gamectx.Scoped("cuvara", FriendCollection), UserID: alice, Key: bob, Version: pair[0].version, Value: `{"state":"friend","since":1}`, PermissionRead: 1},
	}, []*runtime.StorageDelete{{Collection: gamectx.Scoped("cuvara", FriendCollection), UserID: bob, Key: alice, Version: "stale"}}, nil, false)
	if !errors.Is(err, runtime.ErrStorageRejectedVersion) {
		t.Fatalf("error=%v", err)
	}
	assertPair(t, f, "cuvara", alice, bob, StateInviteSent, StateInviteReceived)
}
