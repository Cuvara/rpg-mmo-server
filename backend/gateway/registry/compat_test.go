package registry

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

func TestCheckCompat(t *testing.T) {
	const (
		idA = "sgl1-sha256:aaaa"
		idB = "sgl1-sha256:bbbb"
	)
	server := func(id, contract string) storage.ServerInfo {
		return storage.ServerInfo{ServerID: "srv", SglID: id, EngineContract: contract}
	}
	refuse := CompatPolicy{}
	require := CompatPolicy{RequireSglID: true}
	warn := CompatPolicy{Mode: CompatWarn}

	type compatCase struct {
		name        string
		policy      CompatPolicy
		client      ClientBuild
		server      storage.ServerInfo
		wantOutcome CompatOutcome
		wantReason  string
	}
	tests := []compatCase{
		{"equal", refuse, ClientBuild{idA, "1.2"}, server(idA, "1.2"), CompatMatch, ""},
		{"equal minor", refuse, ClientBuild{idA, "3.0"}, server(idA, "3.0"), CompatMatch, ""},
		{"leading zeros are the same number", refuse, ClientBuild{idA, "01.2"}, server(idA, "1.02"), CompatMatch, ""},
		{"different id", refuse, ClientBuild{idA, "1.2"}, server(idB, "1.2"), CompatMismatchRefused, messages.ReasonSglVersionMismatch},
		{"major mismatch", refuse, ClientBuild{idA, "2.0"}, server(idA, "1.9"), CompatMismatchRefused, messages.ReasonEngineContractMismatch},
		{"major mismatch server ahead", refuse, ClientBuild{idA, "1.0"}, server(idA, "2.0"), CompatMismatchRefused, messages.ReasonEngineContractMismatch},
		{"client minor ahead", refuse, ClientBuild{idA, "1.3"}, server(idA, "1.2"), CompatMismatchRefused, messages.ReasonEngineContractMismatch},
		{"server minor ahead", refuse, ClientBuild{idA, "1.2"}, server(idA, "1.5"), CompatMatch, ""},

		{"empty client", refuse, ClientBuild{}, server(idA, "1.2"), CompatNotChecked, ""},
		{"empty client sgl id with require", require, ClientBuild{"", "1.2"}, server(idA, "1.2"), CompatMismatchRefused, messages.ReasonSglVersionMismatch},
		{"empty client both fields with require", require, ClientBuild{}, server(idA, "1.2"), CompatMismatchRefused, messages.ReasonSglVersionMismatch},
		{"empty client contract with require", require, ClientBuild{idA, ""}, server(idA, "1.2"), CompatMismatchRefused, messages.ReasonEngineContractMismatch},
		{"empty client contract without require", refuse, ClientBuild{idA, ""}, server(idA, "1.2"), CompatNotChecked, ""},

		{"empty server", refuse, ClientBuild{idA, "1.2"}, server("", ""), CompatNotChecked, ""},
		{"empty server with require", require, ClientBuild{idA, "1.2"}, server("", ""), CompatNotChecked, ""},
		{"empty server contract only", refuse, ClientBuild{idA, "1.2"}, server(idA, ""), CompatNotChecked, ""},
		{"empty server sgl id only", refuse, ClientBuild{idA, "1.2"}, server("", "1.2"), CompatNotChecked, ""},
		{"both empty", refuse, ClientBuild{}, server("", ""), CompatNotChecked, ""},
		{"both empty with require", require, ClientBuild{}, server("", ""), CompatMismatchRefused, messages.ReasonSglVersionMismatch},

		{"malformed server", refuse, ClientBuild{idA, "1.2"}, server(idA, "1.2.3"), CompatMismatchRefused, messages.ReasonEngineContractMismatch},
		{"malformed server word", refuse, ClientBuild{idA, "1.2"}, server(idA, "latest"), CompatMismatchRefused, messages.ReasonEngineContractMismatch},
		{"malformed client against empty server", refuse, ClientBuild{idA, "x"}, server(idA, ""), CompatMismatchRefused, messages.ReasonEngineContractMismatch},

		{"id and contract mismatch reports sgl reason", refuse, ClientBuild{idA, "9.0"}, server(idB, "1.0"), CompatMismatchRefused, messages.ReasonSglVersionMismatch},
		{"id mismatch masks malformed contract", refuse, ClientBuild{idA, "bad"}, server(idB, "1.0"), CompatMismatchRefused, messages.ReasonSglVersionMismatch},

		{"warn mode id mismatch", warn, ClientBuild{idA, "1.2"}, server(idB, "1.2"), CompatMismatchWarned, messages.ReasonSglVersionMismatch},
		{"warn mode contract mismatch", warn, ClientBuild{idA, "1.3"}, server(idA, "1.2"), CompatMismatchWarned, messages.ReasonEngineContractMismatch},
		{"warn mode match", warn, ClientBuild{idA, "1.2"}, server(idA, "1.2"), CompatMatch, ""},
		{"explicit refuse mode", CompatPolicy{Mode: CompatRefuse}, ClientBuild{idA, "1.2"}, server(idB, "1.2"), CompatMismatchRefused, messages.ReasonSglVersionMismatch},
	}

	for _, raw := range []string{"1", "1.2.3", "a.b", "-1.2", "+1.2", " 1.2", "1.", ".1", "1.2 ", "1..2", "1,2", "1234567890.1", "1.1234567890", "١.٢"} {
		tests = append(tests, compatCase{fmt.Sprintf("malformed client %q", raw), refuse, ClientBuild{idA, raw}, server(idA, "1.2"), CompatMismatchRefused, messages.ReasonEngineContractMismatch})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := CheckCompat(tt.policy, tt.client, tt.server)
			if d.Outcome != tt.wantOutcome || d.Reason != tt.wantReason {
				t.Fatalf("CheckCompat = (%q, %q); want (%q, %q)", d.Outcome, d.Reason, tt.wantOutcome, tt.wantReason)
			}
			if d.Server != tt.server || d.Client != tt.client {
				t.Fatalf("decision does not carry the judged pair: %+v", d)
			}
			wantAdmitted := tt.wantOutcome != CompatMismatchRefused
			if d.Admitted() != wantAdmitted {
				t.Fatalf("Admitted() = %v; want %v", d.Admitted(), wantAdmitted)
			}
			wantCompatible := tt.wantOutcome == CompatMatch || tt.wantOutcome == CompatNotChecked
			if d.compatible() != wantCompatible {
				t.Fatalf("compatible() = %v; want %v", d.compatible(), wantCompatible)
			}
		})
	}
}

func TestParseEngineContract(t *testing.T) {
	tests := []struct {
		raw          string
		major, minor int
		ok           bool
	}{
		{"0.0", 0, 0, true},
		{"1.2", 1, 2, true},
		{"01.02", 1, 2, true},
		{"999999999.999999999", 999999999, 999999999, true},
		{"1234567890.0", 0, 0, false},
		{"1", 0, 0, false},
		{"1.2.3", 0, 0, false},
		{"", 0, 0, false},
		{".", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			major, minor, ok := parseEngineContract(tt.raw)
			if ok != tt.ok || (ok && (major != tt.major || minor != tt.minor)) {
				t.Fatalf("parseEngineContract(%q) = (%d, %d, %v); want (%d, %d, %v)", tt.raw, major, minor, ok, tt.major, tt.minor, tt.ok)
			}
		})
	}
}

func TestParseCompatMode(t *testing.T) {
	tests := []struct {
		raw     string
		want    CompatMode
		wantErr bool
	}{
		{"", CompatRefuse, false},
		{"refuse", CompatRefuse, false},
		{"warn", CompatWarn, false},
		{"Refuse", "", true},
		{"WARN", "", true},
		{" warn", "", true},
		{"ignore", "", true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.raw), func(t *testing.T) {
			got, err := ParseCompatMode(tt.raw)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("ParseCompatMode(%q) = (%q, %v); want (%q, err=%v)", tt.raw, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestCompatError(t *testing.T) {
	tests := []struct {
		name     string
		reason   string
		sentinel error
	}{
		{"sgl", messages.ReasonSglVersionMismatch, ErrSglVersionMismatch},
		{"engine contract", messages.ReasonEngineContractMismatch, ErrEngineContractMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := CompatDecision{
				Outcome: CompatMismatchRefused,
				Reason:  tt.reason,
				Client:  ClientBuild{SglID: "client-id", EngineContract: "1.3"},
				Server:  storage.ServerInfo{ServerID: "srv-1", SglID: "server-id", EngineContract: "1.2"},
			}
			err := fmt.Errorf("assign map: %w", &CompatError{Decision: d})
			if !errors.Is(err, tt.sentinel) {
				t.Fatalf("errors.Is(%v, %v) = false", err, tt.sentinel)
			}
			if errors.Is(err, ErrNoServerAvailable) || errors.Is(err, ErrFleetMapMismatch) || errors.Is(err, ErrServerStarting) {
				t.Fatalf("CompatError must not wrap a capacity or fleet error: %v", err)
			}
			got, ok := CompatRefusal(err)
			if !ok || got != d {
				t.Fatalf("CompatRefusal = (%+v, %v); want (%+v, true)", got, ok, d)
			}
			msg := err.Error()
			for _, want := range []string{tt.reason, "client-id", "1.3", "srv-1", "server-id", "1.2"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("error %q does not name %q", msg, want)
				}
			}
		})
	}

	if _, ok := CompatRefusal(ErrNoServerAvailable); ok {
		t.Fatal("CompatRefusal accepted a non-compat error")
	}
	if _, ok := CompatRefusal(nil); ok {
		t.Fatal("CompatRefusal accepted nil")
	}
}

func TestLogValue(t *testing.T) {
	long := strings.Repeat("x", 500)
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"short", "sgl1-sha256:00", "sgl1-sha256:00"},
		{"exactly the cap", long[:128], long[:128]},
		{"over the cap", long, long[:128] + "..."},
		// 127 ASCII bytes then a 3-byte rune straddling the cap: the cut backs off
		// to the rune start instead of emitting half a rune.
		{"rune boundary", long[:127] + "€" + long, long[:127] + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LogValue(tt.in); got != tt.want {
				t.Fatalf("LogValue = %q (len %d); want %q (len %d)", got, len(got), tt.want, len(tt.want))
			}
		})
	}
}
