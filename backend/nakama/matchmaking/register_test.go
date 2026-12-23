package matchmaking

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

type regBeforeFn = func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error)

// regInit is a runtime.Initializer that records the ids Register uses. Only the
// methods Register calls are implemented; any other call hits the nil embedded
// interface and panics.
type regInit struct {
	runtime.Initializer

	calls     []string // every registration in order: "before:Id", "after:Id", "processor", "matched", "rpc:id"
	before    map[string]regBeforeFn
	failOn    string // a calls entry that returns errRegister instead of registering
	processor bool
	matched   bool
	rpcs      map[string]bool
}

var errRegister = errors.New("register refused")

func newRegInit() *regInit {
	return &regInit{before: map[string]regBeforeFn{}, rpcs: map[string]bool{}}
}

func (r *regInit) record(call string) error {
	if call == r.failOn {
		return errRegister
	}
	r.calls = append(r.calls, call)
	return nil
}

func (r *regInit) RegisterBeforeRt(id string, fn func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error)) error {
	if err := r.record("before:" + id); err != nil {
		return err
	}
	r.before[id] = fn
	return nil
}

func (r *regInit) RegisterAfterRt(id string, _ func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, out, in *rtapi.Envelope) error) error {
	return r.record("after:" + id)
}

func (r *regInit) RegisterMatchmakerProcessor(_ func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, entries []runtime.MatchmakerEntry) [][]runtime.MatchmakerEntry) error {
	if err := r.record("processor"); err != nil {
		return err
	}
	r.processor = true
	return nil
}

func (r *regInit) RegisterMatchmakerMatched(_ func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, entries []runtime.MatchmakerEntry) (string, error)) error {
	if err := r.record("matched"); err != nil {
		return err
	}
	r.matched = true
	return nil
}

func (r *regInit) RegisterRpc(id string, _ func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error)) error {
	if err := r.record("rpc:" + id); err != nil {
		return err
	}
	r.rpcs[id] = true
	return nil
}

// regLogger counts warnings and info lines.
type regLogger struct {
	noopLogger
	warns *int
	infos *int
}

func (l regLogger) Warn(string, ...interface{}) { *l.warns++ }
func (l regLogger) Info(string, ...interface{}) { *l.infos++ }

// regCtx is a plugin-start context carrying env.
func regCtx(env map[string]string) context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, env)
}

func regEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		gamectx.EnvGames: "cuvara,zeta",
		EnvContent:       `{"cuvara":{"crypt":{"min_players":2,"max_players":4}},"zeta":{"vault":{"min_players":2,"max_players":3}}}`,
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func TestRegisterRegistersEverything(t *testing.T) {
	init := newRegInit()
	var warns, infos int
	logger := regLogger{warns: &warns, infos: &infos}
	if err := Register(regCtx(regEnv(nil)), logger, init, Options{Now: fixedNow}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	want := []string{
		"before:MatchmakerAdd",
		"after:MatchmakerAdd",
		"before:MatchmakerRemove",
		"processor",
		"matched",
		"rpc:match_get",
		"before:PartyMatchmakerAdd",
		"before:PartyMatchmakerRemove",
		"before:MatchCreate",
		"before:MatchJoin",
		"before:MatchDataSend",
	}
	if !reflect.DeepEqual(init.calls, want) {
		t.Errorf("registrations =\n  %v\nwant\n  %v", init.calls, want)
	}
	if !init.processor || !init.matched || !init.rpcs[RPCMatchGet] {
		t.Errorf("processor=%v matched=%v rpcs=%v, want all registered", init.processor, init.matched, init.rpcs)
	}
	if warns != 0 || infos != 1 {
		t.Errorf("logged %d warnings and %d info lines, want 0 and 1", warns, infos)
	}
}

func TestRegisterPartyCreateAndJoinAreNotRegistered(t *testing.T) {
	init := newRegInit()
	if err := Register(regCtx(regEnv(nil)), noopLogger{}, init, Options{}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	for _, call := range init.calls {
		if strings.Contains(call, "PartyCreate") || strings.Contains(call, "PartyJoin") {
			t.Errorf("registered %q: PartyCreate and PartyJoin belong to the social package", call)
		}
	}
}

func TestRegisterNoContentWarns(t *testing.T) {
	env := map[string]string{gamectx.EnvGames: "cuvara"}
	init := newRegInit()
	var warns, infos int
	logger := regLogger{warns: &warns, infos: &infos}
	if err := Register(regCtx(env), logger, init, Options{}); err != nil {
		t.Fatalf("Register without content: %v", err)
	}
	if warns != 1 || infos != 0 {
		t.Errorf("logged %d warnings and %d info lines, want 1 and 0", warns, infos)
	}
	if len(init.calls) == 0 {
		t.Error("nothing registered: the hooks must exist even with no content, so tickets are refused")
	}
}

func TestRegisterMissingEnvIsNoContent(t *testing.T) {
	init := newRegInit()
	if err := Register(context.Background(), noopLogger{}, init, Options{}); err != nil {
		t.Fatalf("Register without an env map: %v", err)
	}
	if len(init.calls) == 0 {
		t.Error("nothing registered")
	}
}

func TestRegisterBadConfigFails(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{"content is not JSON", regEnv(map[string]string{EnvContent: "not json"})},
		{"content min below 2", regEnv(map[string]string{EnvContent: `{"cuvara":{"crypt":{"min_players":1,"max_players":4}}}`})},
		{"content game id invalid", regEnv(map[string]string{EnvContent: `{"BAD GAME":{"crypt":{"min_players":2,"max_players":4}}}`})},
		{"ticket ttl is not a duration", regEnv(map[string]string{EnvTicketTTL: "soon"})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			init := newRegInit()
			err := Register(regCtx(tc.env), noopLogger{}, init, Options{})
			if err == nil {
				t.Fatal("Register succeeded, want an error")
			}
			if !errors.Is(err, ErrConfig) {
				t.Errorf("err = %v, want it to wrap ErrConfig", err)
			}
			if len(init.calls) != 0 {
				t.Errorf("registered %v before failing, want nothing", init.calls)
			}
		})
	}
}

func TestRegisterWrapsInitializerErrors(t *testing.T) {
	// A refusal at every step is returned wrapped, and nothing after it runs.
	full := []string{
		"before:MatchmakerAdd",
		"after:MatchmakerAdd",
		"before:MatchmakerRemove",
		"processor",
		"matched",
		"rpc:match_get",
		"before:PartyMatchmakerAdd",
		"before:PartyMatchmakerRemove",
		"before:MatchCreate",
		"before:MatchJoin",
		"before:MatchDataSend",
	}
	for i, failOn := range full {
		t.Run(failOn, func(t *testing.T) {
			init := newRegInit()
			init.failOn = failOn
			err := Register(regCtx(regEnv(nil)), noopLogger{}, init, Options{})
			if !errors.Is(err, errRegister) {
				t.Fatalf("err = %v, want it to wrap the initializer error", err)
			}
			if !slices.Equal(init.calls, full[:i]) {
				t.Errorf("registered %v before the failure, want %v", init.calls, full[:i])
			}
		})
	}
}

func TestDisabledRealtimeHooksSwallowTheMessage(t *testing.T) {
	init := newRegInit()
	if err := Register(regCtx(regEnv(nil)), noopLogger{}, init, Options{}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(DisabledRealtimeMessages) != 5 {
		t.Fatalf("DisabledRealtimeMessages = %v, want 5 ids", DisabledRealtimeMessages)
	}
	in := &rtapi.Envelope{Message: &rtapi.Envelope_MatchCreate{MatchCreate: &rtapi.MatchCreate{}}}
	for _, id := range DisabledRealtimeMessages {
		fn, ok := init.before[id]
		if !ok {
			t.Errorf("%s has no before-hook", id)
			continue
		}
		out, err := fn(context.Background(), noopLogger{}, nil, nil, in)
		if out != nil || err != nil {
			t.Errorf("%s hook = (%v, %v), want (nil, nil)", id, out, err)
		}
	}
}

func TestDisabledRealtimeMessagesAreKnown(t *testing.T) {
	for _, id := range DisabledRealtimeMessages {
		if !KnownRealtimeMessage(id) {
			t.Errorf("%q is not a known realtime message", id)
		}
	}
}

func TestKnownRealtimeMessage(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"MatchmakerAdd", true},
		{"MatchmakerRemove", true},
		{"PartyMatchmakerAdd", true},
		{"PartyMatchmakerRemove", true},
		{"MatchCreate", true},
		{"MatchJoin", true},
		{"MatchDataSend", true},
		{"ChannelJoin", true},
		{"matchmakeradd", true}, // case-insensitive, like Nakama's own lookup
		{"MATCHMAKERADD", true},
		{"MatchmakerAddd", false},
		{"MatchmakerTicketx", false},
		{"", false},
		{"get_time", false},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			if got := KnownRealtimeMessage(tc.id); got != tc.want {
				t.Errorf("KnownRealtimeMessage(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}
