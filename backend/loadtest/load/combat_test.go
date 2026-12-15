package load

import (
	"math"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

func TestNearestCombatObservation(t *testing.T) {
	self := messages.EntitySnapshot{ID: "self", Type: "player", HP: 100, X: 10, Y: 10}
	mob := func(id string, x float32, hp int) messages.EntitySnapshot {
		return messages.EntitySnapshot{ID: id, Type: "mob", HP: hp, X: x, Y: 10}
	}
	for _, tc := range []struct {
		name     string
		self     messages.EntitySnapshot
		entities []messages.EntitySnapshot
		want     string
	}{
		{"nearest", self, []messages.EntitySnapshot{mob("far", 20, 10), mob("near", 11, 10)}, "near"},
		{"dead enemy", self, []messages.EntitySnapshot{mob("dead", 10, 0), mob("alive", 12, 1)}, "alive"},
		{"tie uses id", self, []messages.EntitySnapshot{mob("b", 9, 1), mob("a", 11, 1)}, "a"},
		{"no enemies", self, nil, ""},
		{"dead self", messages.EntitySnapshot{ID: "self", HP: 0}, []messages.EntitySnapshot{mob("mob", 10, 1)}, ""},
		{"missing self", messages.EntitySnapshot{}, []messages.EntitySnapshot{mob("mob", 10, 1)}, ""},
		{"ignore players", self, []messages.EntitySnapshot{{ID: "other", Type: "player", HP: 100, X: 10, Y: 10}}, ""},
		{"ignore invalid position", self, []messages.EntitySnapshot{mob("nan", float32(math.NaN()), 1)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := messages.NewSnapshotState()
			state.Entities[tc.self.ID] = tc.self
			for _, e := range tc.entities {
				state.Entities[e.ID] = e
			}
			obs := nearestCombatObservation(state, "self", time.Now())
			got := ""
			if obs != nil {
				got = obs.target
			}
			if got != tc.want {
				t.Fatalf("target = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCombatInput(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		obs    *combatObservation
		next   uint64
		move   bool
		attack string
	}{
		{"no observation", nil, 0, false, ""},
		{"approach", &combatObservation{target: "mob", dx: 3, dy: 4, tick: 100, at: now}, 0, true, ""},
		{"in range", &combatObservation{target: "mob", dx: combatReach, tick: 100, at: now}, 100, false, "mob"},
		{"coincident", &combatObservation{target: "mob", tick: 100, at: now}, 0, false, "mob"},
		{"cooldown", &combatObservation{target: "mob", dx: 1, tick: 100, at: now}, 101, false, ""},
		{"stale snapshot", &combatObservation{target: "mob", tick: 100, at: now.Add(-2 * time.Second)}, 0, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, y, attack := combatInput(tc.obs, now, tc.next)
			if attack != tc.attack || ((x != 0 || y != 0) != tc.move) {
				t.Fatalf("input = (%g,%g,%q), want move=%v attack=%q", x, y, attack, tc.move, tc.attack)
			}
			if tc.move && math.Abs(math.Hypot(float64(x), float64(y))-1) > 1e-6 {
				t.Fatal("movement must be a unit vector")
			}
		})
	}
}

func TestCombatMergeAndRetarget(t *testing.T) {
	state := messages.NewSnapshotState()
	apply := func(snap messages.SnapshotMessage) {
		t.Helper()
		expandCombatFields(state, &snap)
		if err := state.Apply(snap); err != nil {
			t.Fatal(err)
		}
	}
	apply(messages.SnapshotMessage{Full: true, Tick: 1, Entities: []messages.EntitySnapshot{
		{ID: "self", Handle: 1, Type: "player", HP: 100, X: 10, Y: 10},
		{ID: "a", Handle: 2, Type: "mob", HP: 10, X: 11, Y: 10},
		{ID: "b", Handle: 3, Type: "mob", HP: 10, X: 12, Y: 10},
	}})
	// Handle-only position updates must preserve type, HP and the other axis.
	apply(messages.SnapshotMessage{Tick: 2, Entities: []messages.EntitySnapshot{{Handle: 2, X: 10, ChangedFields: 0x1}}})
	if obs := nearestCombatObservation(state, "self", time.Now()); obs == nil || obs.target != "a" || obs.dy != 0 {
		t.Fatalf("partial merge: %+v", obs)
	}
	// Explicit zero HP is death, even though proto omits its scalar bytes.
	apply(messages.SnapshotMessage{Tick: 3, Entities: []messages.EntitySnapshot{{Handle: 2, HP: 0, ChangedFields: 0x4}}})
	if obs := nearestCombatObservation(state, "self", time.Now()); obs == nil || obs.target != "b" {
		t.Fatalf("death retarget: %+v", obs)
	}
	apply(messages.SnapshotMessage{Tick: 4, Removed: []string{"b"}})
	if obs := nearestCombatObservation(state, "self", time.Now()); obs != nil {
		t.Fatalf("despawn retained: %+v", obs)
	}
	apply(messages.SnapshotMessage{Full: true, Tick: 5})
	if obs := nearestCombatObservation(state, "self", time.Now()); obs != nil {
		t.Fatalf("keyframe retained: %+v", obs)
	}
}

func TestCombatCooldownTicks(t *testing.T) {
	for _, tc := range []struct {
		hz   float64
		want uint64
	}{{0, 46}, {15, 13}, {60, 46}, {120, 91}} {
		if got := combatCooldownTicks(tc.hz); got != tc.want {
			t.Errorf("cooldown(%g)=%d, want %d", tc.hz, got, tc.want)
		}
	}
}

func TestAttackFlagValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
		bad  bool
	}{
		{"default off", nil, "", false},
		{"explicit off", []string{"-attack", "off"}, "off", false},
		{"nearest", []string{"-attack", "nearest"}, "nearest", false},
		{"invalid", []string{"-attack", "random"}, "", true},
		{"abuse conflict", []string{"-attack", "nearest", "-abuse", "attack", "-abuse-players", "1"}, "", true},
		{"inactive abuse", []string{"-attack", "nearest", "-abuse", "attack", "-abuse-players", "0"}, "nearest", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadConfig(env(map[string]string{"JWT_SECRET": "s"}), tc.args)
			if (err != nil) != tc.bad {
				t.Fatalf("error=%v, want bad=%v", err, tc.bad)
			}
			if !tc.bad && cfg.Attack != tc.want {
				t.Fatalf("attack=%q, want %q", cfg.Attack, tc.want)
			}
		})
	}
}
