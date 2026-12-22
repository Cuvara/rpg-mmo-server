package registry

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// SGL compatibility at EnterWorld (gateway DESIGN.md "SGL compatibility at
// EnterWorld"). The client advertises the Shared.GameLogic content id and the
// engine contract it was built against; every game server publishes its own in
// its servers:id registry entry. CheckCompat decides, per (client, server) pair,
// whether the gateway may send that client to that server.
//
// The game server keeps its own JoinToken-time check; this is the earlier,
// cheaper refusal that also lets the gateway prefer a compatible server when a
// fleet is mid-rollout.

// ClientBuild is what the client advertised in EnterWorldRequest.
type ClientBuild struct {
	SglID          string
	EngineContract string
}

// CompatMode chooses what a mismatch does.
type CompatMode string

const (
	// CompatRefuse refuses a mismatching client. It is the default.
	CompatRefuse CompatMode = "refuse"
	// CompatWarn admits a mismatching client and records the mismatch. It exists
	// for rollouts, where refusing would lock out a client fleet that has not
	// updated yet.
	CompatWarn CompatMode = "warn"
)

// ParseCompatMode parses the --sgl-mismatch flag value. An empty value means
// CompatRefuse; the match is case-sensitive; any other value is an error.
func ParseCompatMode(raw string) (CompatMode, error) {
	switch raw {
	case "", string(CompatRefuse):
		return CompatRefuse, nil
	case string(CompatWarn):
		return CompatWarn, nil
	default:
		return "", fmt.Errorf("invalid sgl mismatch mode %q: want %q or %q", raw, CompatRefuse, CompatWarn)
	}
}

// CompatPolicy is the gateway's admission policy (flags --require-sgl-id,
// --sgl-mismatch). The zero value admits legacy clients and refuses mismatches.
type CompatPolicy struct {
	// RequireSglID refuses a client that sends no SGL id or no engine contract.
	// Default false: legacy clients keep joining.
	RequireSglID bool
	// Mode is what a mismatch does. "" means CompatRefuse.
	Mode CompatMode
}

func (p CompatPolicy) warn() bool { return p.Mode == CompatWarn }

// CompatOutcome is the metric/log outcome of one decision.
type CompatOutcome string

const (
	CompatMatch           CompatOutcome = "match"
	CompatNotChecked      CompatOutcome = "not_checked"
	CompatMismatchRefused CompatOutcome = "mismatch_refused"
	CompatMismatchWarned  CompatOutcome = "mismatch_warned"
)

// CompatDecision is CheckCompat's answer for one (client, server) pair.
type CompatDecision struct {
	Outcome CompatOutcome
	// Reason is "" unless the outcome is a mismatch, in which case it is
	// messages.ReasonSglVersionMismatch or messages.ReasonEngineContractMismatch.
	Reason string
	// Client is the build that was judged.
	Client ClientBuild
	// Server is the server judged; its SglID / EngineContract are echoed to the
	// client.
	Server storage.ServerInfo
}

// Admitted reports whether the client may be sent to the server. A warned
// mismatch is admitted.
func (d CompatDecision) Admitted() bool { return d.Outcome != CompatMismatchRefused }

// compatible reports whether the pair has no mismatch at all. Unlike Admitted it
// is false for a warned mismatch, which is what selection must prefer against.
func (d CompatDecision) compatible() bool {
	return d.Outcome == CompatMatch || d.Outcome == CompatNotChecked
}

// CheckCompat is pure and deterministic. Rules, in order:
//
//  1. SGL id: an empty client id is a mismatch only with RequireSglID, else not
//     checked; an empty server id is not checked; otherwise exact equality.
//  2. Engine contract, only when the SGL id did not mismatch (the SGL id reason
//     wins): an empty client value is a mismatch only with RequireSglID; a
//     malformed client value is a mismatch even when the server is empty; an
//     empty server value is not checked; a malformed server value is a mismatch
//     (compatibility cannot be proven); otherwise same MAJOR and server MINOR >=
//     client MINOR.
//  3. Any mismatch is refused or warned by p.Mode; both dimensions checked and
//     passed is a match; anything else is not checked.
func CheckCompat(p CompatPolicy, client ClientBuild, server storage.ServerInfo) CompatDecision {
	d := CompatDecision{Client: client, Server: server}

	sglOK := false
	switch {
	case client.SglID == "":
		if p.RequireSglID {
			d.Reason = messages.ReasonSglVersionMismatch
		}
	case server.SglID == "":
	case client.SglID != server.SglID:
		d.Reason = messages.ReasonSglVersionMismatch
	default:
		sglOK = true
	}

	contractOK := false
	if d.Reason == "" {
		contractOK, d.Reason = checkEngineContract(p, client.EngineContract, server.EngineContract)
	}

	switch {
	case d.Reason != "" && p.warn():
		d.Outcome = CompatMismatchWarned
	case d.Reason != "":
		d.Outcome = CompatMismatchRefused
	case sglOK && contractOK:
		d.Outcome = CompatMatch
	default:
		d.Outcome = CompatNotChecked
	}
	return d
}

// checkEngineContract applies rule 2 of CheckCompat. ok is true only when both
// values were well formed and compatible; reason is non-empty on a mismatch.
func checkEngineContract(p CompatPolicy, client, server string) (ok bool, reason string) {
	if client == "" {
		if p.RequireSglID {
			// A client that sends one field sends both (gw-wire added them
			// together), so a missing contract under the require flag is refused.
			return false, messages.ReasonEngineContractMismatch
		}
		return false, ""
	}
	clientMajor, clientMinor, wellFormed := parseEngineContract(client)
	if !wellFormed {
		return false, messages.ReasonEngineContractMismatch
	}
	if server == "" {
		return false, ""
	}
	serverMajor, serverMinor, wellFormed := parseEngineContract(server)
	if !wellFormed {
		return false, messages.ReasonEngineContractMismatch
	}
	if clientMajor == serverMajor && serverMinor >= clientMinor {
		return true, ""
	}
	return false, messages.ReasonEngineContractMismatch
}

// maxContractPartDigits bounds each MAJOR / MINOR part so it always fits an int.
const maxContractPartDigits = 9

// parseEngineContract parses MAJOR.MINOR: one to nine ASCII digits on each side
// of exactly one dot, no sign, no spaces, no third part. Leading zeros are
// allowed ("01.2" is 1.2).
func parseEngineContract(s string) (major, minor int, ok bool) {
	part, digits := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			if digits == maxContractPartDigits {
				return 0, 0, false
			}
			digits++
			if part == 0 {
				major = major*10 + int(c-'0')
			} else {
				minor = minor*10 + int(c-'0')
			}
		case c == '.' && part == 0 && digits > 0:
			part, digits = 1, 0
		default:
			return 0, 0, false
		}
	}
	if part != 1 || digits == 0 {
		return 0, 0, false
	}
	return major, minor, true
}

// ErrSglVersionMismatch is the sentinel a CompatError with reason
// messages.ReasonSglVersionMismatch unwraps to.
var ErrSglVersionMismatch = errors.New("client sgl id does not match the game server")

// ErrEngineContractMismatch is the sentinel a CompatError with reason
// messages.ReasonEngineContractMismatch unwraps to.
var ErrEngineContractMismatch = errors.New("client engine contract is not compatible with the game server")

// CompatError is a refusal by the SGL compatibility check. It is deliberately
// not a flavour of ErrNoServerAvailable or ErrFleetMapMismatch: the map is
// served and not full, the client build is wrong, and the client must update
// rather than retry.
type CompatError struct {
	Decision CompatDecision
}

func (e *CompatError) Error() string {
	d := e.Decision
	return fmt.Sprintf("%s: client sgl_id %q engine_contract %q; server %q sgl_id %q engine_contract %q",
		d.Reason, LogValue(d.Client.SglID), LogValue(d.Client.EngineContract),
		d.Server.ServerID, d.Server.SglID, d.Server.EngineContract)
}

// Unwrap returns ErrEngineContractMismatch for an engine contract refusal and
// ErrSglVersionMismatch otherwise.
func (e *CompatError) Unwrap() error {
	if e.Decision.Reason == messages.ReasonEngineContractMismatch {
		return ErrEngineContractMismatch
	}
	return ErrSglVersionMismatch
}

// CompatRefusal reports whether err is (or wraps) a CompatError and returns its
// decision.
func CompatRefusal(err error) (CompatDecision, bool) {
	var ce *CompatError
	if errors.As(err, &ce) {
		return ce.Decision, true
	}
	return CompatDecision{}, false
}

// maxLogValueBytes caps a client-supplied value in logs and errors.
const maxLogValueBytes = 128

// LogValue caps an untrusted client string at 128 bytes (plus "...") for
// logging. The cut backs off to a UTF-8 rune boundary.
func LogValue(s string) string {
	if len(s) <= maxLogValueBytes {
		return s
	}
	cut := maxLogValueBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}
