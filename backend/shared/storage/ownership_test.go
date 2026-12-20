package storage_test

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
	"github.com/redis/go-redis/v9"
)

type ownershipHarness struct {
	s       storage.SessionOwnershipStore
	advance func(time.Duration)
}

func TestSessionOwnershipStore(t *testing.T) {
	factories := []struct {
		name string
		new  func(*testing.T) ownershipHarness
	}{
		{"memory", func(*testing.T) ownershipHarness {
			return ownershipHarness{storage.NewMemorySessionStore(), time.Sleep}
		}},
		{"redis", func(t *testing.T) ownershipHarness {
			mr := miniredis.RunT(t)
			c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = c.Close() })
			return ownershipHarness{redisstore.NewSessionStoreWithClient(c), mr.FastForward}
		}},
	}
	cases := []struct {
		name string
		run  func(*testing.T, ownershipHarness)
	}{
		{"conditional_matching", testOwnershipMatching},
		{"swap_previous_and_copies", testOwnershipSwap},
		{"expiry_and_refresh", testOwnershipExpiry},
		{"invalid_ttl", testOwnershipInvalidTTL},
		{"concurrent_swap", testOwnershipConcurrent},
	}
	for _, f := range factories {
		t.Run(f.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) { tc.run(t, f.new(t)) })
			}
		})
	}
}

var ownerValue = []byte(`{"owner_token":"a","value":1}`)

func testOwnershipMatching(t *testing.T, h ownershipHarness) {
	ctx := context.Background()
	cases := []struct {
		name, value, token string
		match              bool
	}{
		{"absent", "", "a", false},
		{"matching", string(ownerValue), "a", true},
		{"other_token", string(ownerValue), "b", false},
		{"empty_token", `{"owner_token":""}`, "", false},
		{"empty_token_existing_owner", string(ownerValue), "", false},
		{"non_json", "not-json", "a", false},
		{"missing_owner", `{}`, "a", false},
		{"number_owner", `{"owner_token":7}`, "7", false},
		{"null_owner", `{"owner_token":null}`, "a", false},
		{"array", `["a"]`, "a", false},
		{"scalar", `"a"`, "a", false},
		{"null", `null`, "a", false},
	}
	ops := []struct {
		name string
		run  func(string, string) (bool, error)
	}{
		{"set", func(k, tok string) (bool, error) {
			return h.s.SetIfOwner(ctx, k, tok, []byte(`{"owner_token":"b"}`), time.Minute)
		}},
		{"refresh", func(k, tok string) (bool, error) { return h.s.RefreshIfOwner(ctx, k, tok, time.Minute) }},
		{"delete", func(k, tok string) (bool, error) { return h.s.DeleteIfOwner(ctx, k, tok) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, op := range ops {
				t.Run(op.name, func(t *testing.T) {
					key := tc.name + op.name
					if tc.value != "" {
						if err := h.s.Set(ctx, key, []byte(tc.value), time.Minute); err != nil {
							t.Fatal(err)
						}
					}
					ok, err := op.run(key, tc.token)
					if err != nil || ok != tc.match {
						t.Fatalf("got %v, %v; match=%v", ok, err, tc.match)
					}
					got, err := h.s.Get(ctx, key)
					if tc.value == "" || (tc.match && op.name == "delete") {
						if err == nil {
							t.Fatalf("unexpected value %q", got)
						}
						return
					}
					want := tc.value
					if tc.match && op.name == "set" {
						want = `{"owner_token":"b"}`
					}
					if err != nil || string(got) != want {
						t.Fatalf("value=%q err=%v want=%s", got, err, want)
					}
				})
			}
		})
	}
}

func testOwnershipSwap(t *testing.T, h ownershipHarness) {
	ctx := context.Background()
	input := append([]byte{}, ownerValue...)
	prev, err := h.s.Swap(ctx, "key", input, time.Minute)
	if err != nil || prev != nil {
		t.Fatalf("first swap: %q %v", prev, err)
	}
	input[0] = 'x'
	prev, err = h.s.Swap(ctx, "key", []byte{}, time.Minute)
	if err != nil || !bytes.Equal(prev, ownerValue) {
		t.Fatalf("previous: %q %v", prev, err)
	}
	prev[0] = 'x'
	prev, err = h.s.Swap(ctx, "key", ownerValue, time.Minute)
	if err != nil || prev == nil || len(prev) != 0 {
		t.Fatalf("empty previous: %v %v", prev, err)
	}
	got, err := h.s.Get(ctx, "key")
	if err != nil || !bytes.Equal(got, ownerValue) {
		t.Fatalf("current: %q %v", got, err)
	}
}

func testOwnershipExpiry(t *testing.T, h ownershipHarness) {
	ctx := context.Background()
	for _, op := range []string{"swap", "set", "refresh"} {
		t.Run(op, func(t *testing.T) {
			const ttl = 100*time.Millisecond + 1
			if _, err := h.s.Swap(ctx, op, ownerValue, time.Hour); err != nil {
				t.Fatal(err)
			}
			var err error
			ok := true
			switch op {
			case "swap":
				_, err = h.s.Swap(ctx, op, ownerValue, ttl)
			case "set":
				ok, err = h.s.SetIfOwner(ctx, op, "a", ownerValue, ttl)
			case "refresh":
				ok, err = h.s.RefreshIfOwner(ctx, op, "a", ttl)
			}
			if err != nil || !ok {
				t.Fatalf("write ttl: %v %v", ok, err)
			}
			// Redis logical time pins rounding without scheduler noise.
			if _, memory := h.s.(*storage.MemorySessionStore); !memory {
				h.advance(100 * time.Millisecond)
				if _, err := h.s.Get(ctx, op); err != nil {
					t.Fatalf("rounded TTL expired early: %v", err)
				}
			}
			h.advance(150 * time.Millisecond)
			if ok, err := h.s.RefreshIfOwner(ctx, op, "a", time.Minute); err != nil || ok {
				t.Fatalf("expired refresh: %v %v", ok, err)
			}
			if ok, err := h.s.SetIfOwner(ctx, op, "a", ownerValue, time.Minute); err != nil || ok {
				t.Fatalf("expired set: %v %v", ok, err)
			}
			if ok, err := h.s.DeleteIfOwner(ctx, op, "a"); err != nil || ok {
				t.Fatalf("expired delete: %v %v", ok, err)
			}
			if prev, err := h.s.Swap(ctx, op, ownerValue, time.Minute); err != nil || prev != nil {
				t.Fatalf("expired previous: %q %v", prev, err)
			}
		})
	}
	if _, err := h.s.Swap(ctx, "renew", ownerValue, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if ok, err := h.s.RefreshIfOwner(ctx, "renew", "a", time.Hour); err != nil || !ok {
		t.Fatalf("renew: %v %v", ok, err)
	}
	h.advance(150 * time.Millisecond)
	if _, err := h.s.Get(ctx, "renew"); err != nil {
		t.Fatalf("TTL not extended: %v", err)
	}
}

func testOwnershipInvalidTTL(t *testing.T, h ownershipHarness) {
	ctx := context.Background()
	for _, ttl := range []time.Duration{0, -1, time.Duration(math.MaxInt64)} {
		if _, err := h.s.Swap(ctx, "invalid", ownerValue, time.Hour); err != nil {
			t.Fatal(err)
		}
		if _, err := h.s.Swap(ctx, "invalid", ownerValue, ttl); err == nil {
			t.Fatalf("swap accepted %v", ttl)
		}
		if _, err := h.s.SetIfOwner(ctx, "invalid", "a", ownerValue, ttl); err == nil {
			t.Fatalf("set accepted %v", ttl)
		}
		if _, err := h.s.RefreshIfOwner(ctx, "invalid", "a", ttl); err == nil {
			t.Fatalf("refresh accepted %v", ttl)
		}
	}
}

func testOwnershipConcurrent(t *testing.T, h ownershipHarness) {
	ctx := context.Background()
	const n = 32
	type result struct {
		value, prev []byte
		err         error
	}
	results := make(chan result, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			v := []byte(fmt.Sprintf(`{"owner_token":"%d"}`, i))
			prev, err := h.s.Swap(ctx, "race", v, time.Minute)
			results <- result{v, prev, err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	all := map[string]bool{}
	previous := map[string]bool{}
	nilCount := 0
	for r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		all[string(r.value)] = true
		if r.prev == nil {
			nilCount++
		} else {
			if previous[string(r.prev)] {
				t.Fatalf("duplicate predecessor %q", r.prev)
			}
			previous[string(r.prev)] = true
		}
	}
	if nilCount != 1 || len(previous) != n-1 {
		t.Fatalf("nil=%d predecessors=%d", nilCount, len(previous))
	}
	live, err := h.s.Get(ctx, "race")
	if err != nil || !all[string(live)] || previous[string(live)] {
		t.Fatalf("invalid live value %q: %v", live, err)
	}
	for v := range previous {
		if !all[v] {
			t.Fatalf("unknown predecessor %q", v)
		}
	}
}
