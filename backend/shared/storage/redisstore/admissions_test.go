package redisstore

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

func TestPublishAdmissionsScriptMatchesFixture(t *testing.T) {
	fixture, err := os.ReadFile("testdata/publish_admissions.lua")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(fixture), "\r\n", "\n") != strings.ReplaceAll(publishAdmissionsScriptSource, "\r\n", "\n") {
		t.Fatal("embedded publish script differs from the canonical fixture")
	}
}

func TestPublishAdmissions(t *testing.T) {
	cases := []struct {
		name       string
		gameID     string
		storedGame string // Empty and absent hash fields both mean the default game.
		omitGame   bool
		missing    bool
		users      []string
		wantOK     bool
	}{
		{name: "default_game", storedGame: constants.DefaultGameID, users: []string{"one", "two"}, wantOK: true},
		{name: "explicit_default_game", gameID: constants.DefaultGameID, storedGame: constants.DefaultGameID, users: []string{"one"}, wantOK: true},
		{name: "non_default_game", gameID: "ember", storedGame: "ember", users: []string{"one", "two"}, wantOK: true},
		{name: "absent_game_is_default", omitGame: true, users: []string{"one"}, wantOK: true},
		{name: "empty_game_is_default", users: []string{"one"}, wantOK: true},
		{name: "empty_list_deletes_set", storedGame: constants.DefaultGameID, wantOK: true},
		{name: "missing_hash_writes_nothing", missing: true, users: []string{"one"}},
		{name: "foreign_game_writes_nothing", gameID: "ember", storedGame: constants.DefaultGameID, users: []string{"one"}},
		{name: "default_cannot_publish_foreign_game", storedGame: "ember", users: []string{"one"}},
		{name: "legacy_default_rejects_foreign_game", gameID: "ember", omitGame: true, users: []string{"one"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mr, client := newTestRedis(t)
			ctx := context.Background()
			const ttl = 45 * time.Second
			r := NewServerRegistryWithClient(client, ttl)
			key := allocationAdmittedKey(tc.gameID, "s")
			if !tc.missing {
				fields := map[string]any{fieldPlayerCount: 9, fieldMapID: "map"}
				if !tc.omitGame {
					fields[fieldGameID] = tc.storedGame
				}
				if err := client.HSet(ctx, serverKey("s"), fields).Err(); err != nil {
					t.Fatal(err)
				}
				if err := client.PExpire(ctx, serverKey("s"), ttl).Err(); err != nil {
					t.Fatal(err)
				}
			}
			// A rejected publish must preserve even a stale admitted set and its TTL.
			if err := client.SAdd(ctx, key, "old").Err(); err != nil {
				t.Fatal(err)
			}
			if err := client.PExpire(ctx, key, 5*time.Second).Err(); err != nil {
				t.Fatal(err)
			}
			before := mr.Dump()
			got, err := r.PublishAdmissions(ctx, "s", tc.gameID, tc.users)
			if err != nil || got != tc.wantOK {
				t.Fatalf("PublishAdmissions = %v, %v; want %v", got, err, tc.wantOK)
			}
			if !tc.wantOK {
				if after := mr.Dump(); after != before {
					t.Fatalf("rejected publish wrote Redis:\nbefore: %s\nafter: %s", before, after)
				}
				if mr.TTL(key) != 5*time.Second {
					t.Errorf("rejected publish changed the admitted TTL: %v", mr.TTL(key))
				}
				return
			}
			if count, err := client.HGet(ctx, serverKey("s"), fieldPlayerCount).Result(); err != nil || count != strconv.Itoa(len(tc.users)) {
				t.Fatalf("player_count = %q, %v; want %d", count, err, len(tc.users))
			}
			members, err := client.SMembers(ctx, key).Result()
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(members)
			want := slices.Clone(tc.users)
			slices.Sort(want)
			if !slices.Equal(members, want) {
				t.Errorf("admitted users = %v; want %v", members, want)
			}
			if len(tc.users) == 0 {
				if mr.Exists(key) {
					t.Error("empty publish retained the admitted key")
				}
			} else if mr.TTL(key) != ttl {
				t.Errorf("admitted TTL = %v; want registry TTL %v", mr.TTL(key), ttl)
			}
			if mr.TTL(serverKey("s")) != ttl {
				t.Errorf("publish changed the registry hash TTL: %v", mr.TTL(serverKey("s")))
			}
		})
	}
}

func TestAllocationAdmittedKey(t *testing.T) {
	for _, tc := range []struct{ gameID, want string }{
		{"", "servers:admitted:cuvara:s"},
		{constants.DefaultGameID, "servers:admitted:cuvara:s"},
		{"ember", "servers:admitted:ember:s"},
	} {
		if got := allocationAdmittedKey(tc.gameID, "s"); got != tc.want {
			t.Errorf("allocationAdmittedKey(%q) = %q; want %q", tc.gameID, got, tc.want)
		}
	}
}
