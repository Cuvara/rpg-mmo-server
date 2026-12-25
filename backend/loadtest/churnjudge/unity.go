// Package churnjudge adapts the events of the Unity TestLab player to the G5
// continuity judge of the Go churn harness (load.JudgeChurn).
//
// The Go harness records one load.ChurnSample per drop in its result.json. The
// rendered Unity client records no such sample: its TestLab runner writes an
// events.jsonl per player process (one JSON object per line,
// {"t":<realtimeSinceStartup s>,"st":<scenario s>,"event":"<kind>",...}). This
// package turns those events into samples, hands them to load.JudgeChurn together
// with the game server's hold_state log, and maps the per-sample result onto the
// classes of the pre-registration (2026-12-21-g5-unity-churn-prereg.md, 6.2) and
// the verdict rules of its section 8.2. It reuses the Go judge for the match
// between a sample and the server line and for the exact comparison (same entity,
// position within 0.01 units, exact hp); it adds nothing to that comparison.
//
// What it does not judge (see NotJudgedHere): snapshot gaps, the silence of the cut,
// leaked entities, tick p99 and the validity of the host and firewall. Those
// belong to the harness and the server instruments.
package churnjudge

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/loadtest/load"
)

const (
	// Schema versions the verdict file written by this package.
	Schema = "rpg-mmo.churnjudge-unity/v1"

	// DamageEventsSchema is the schema of a damage-events file (the rule-H event
	// source). It is the schema name load.JudgeChurn expects in ChurnStats.
	DamageEventsSchema = "rpg-mmo.churn-events/v1"
)

// Defaults of the judge options (prereg 6.2 and 8.2).
const (
	DefaultBaseHz              = 60.0
	DefaultMinClean            = 20
	DefaultMaxUnevaluableShare = 0.10
	DefaultPreDropTolerance    = 3.0
)

// Verdicts.
const (
	VerdictPass         = "PASS"
	VerdictFail         = "FAIL"
	VerdictInconclusive = "INCONCLUSIVE"
	// VerdictInvalid is a cell excluded for attribution (prereg 6.1 and 8.2): a client
	// reconnected on its own outside every injected drop, or closed its session outside
	// every drop with a client-side cause (its own process exited or crashed and the
	// server gave no close reason), so the cell cannot say what the drop did. An
	// unplanned session close without a client-side cause is FAIL instead (the
	// 2026-12-25 amendment of prereg 8.2). INVALID outranks FAIL and INCONCLUSIVE.
	VerdictInvalid    = "INVALID"
	VerdictNotCounted = "NOT_COUNTED"
)

// Sample classes (the prereg 6.2 classes; the names of the Go judge where one exists).
const (
	ClassCleanPass          = "clean_pass"
	ClassCleanFail          = "clean_fail"
	ClassDamagedRestored    = "damaged_restored"
	ClassDamagedNotRestored = "damaged_not_restored"
	ClassExplained          = "explained_post_resume_damage"
	ClassUnevaluable        = "unevaluable"

	// coreExplained is the class name load.JudgeChurn gives an hp difference that
	// rule H explains; the adapter reports it as ClassExplained.
	coreExplained = "explained_by_post_resume_damage"
)

// Unevaluable reasons of the adapter (the Go judge names its own: quiesce_timeout,
// no_hold_line, ambiguous, hold_line_unresolved, no_timestamps, no_observer).
const (
	ReasonIncompletePreDrop   = "incomplete_pre_drop_state"
	ReasonNoRejoinState       = "no_rejoin_state"
	ReasonNextDropFirst       = "next_drop_before_rejoin"
	ReasonRejoinNotKeyframe   = "rejoin_not_keyframe"
	ReasonIncompleteRejoin    = "incomplete_rejoin_state"
	ReasonNoWallClock         = "no_wall_clock"
	ReasonNoDamageEventSource = "no_damage_event_source"
)

const (
	// matchSlack is the slack the Go judge applies around [drop, join OK] when it
	// matches hold_state lines (load.churnJudgeSlack, unexported there). The
	// hold-cancelled check and the line window use the same number.
	matchSlack = 2 * time.Second

	// restoreEpsilon is the restoration tolerance, in world units: float32 rounding
	// only (load.positionEpsilon, unexported there).
	restoreEpsilon = 0.01

	holdKind    = "hold"
	releaseKind = "release"
)

// Event kinds the adapter reads.
const (
	kindInWorld          = "in_world"
	kindPreDrop          = "pre_drop_state"
	kindRejoinState      = "rejoin_state"
	kindReconnectAttempt = "reconnect_attempt"
	kindReconnected      = "reconnected"
	kindReconnectFailed  = "reconnect_failed"
	kindSessionClosed    = "session_closed"
	kindQuitRequested    = "quit_requested"
	kindFinish           = "finish"
	kindError            = "error"
)

var knownKinds = map[string]bool{
	kindInWorld: true, kindPreDrop: true, kindRejoinState: true, kindReconnectAttempt: true,
	kindReconnected: true, kindReconnectFailed: true, kindSessionClosed: true,
	kindQuitRequested: true, kindFinish: true, kindError: true,
}

// Finish outcomes of TestLabRunner that end a run normally. Any other outcome (error,
// aborted, destroyed, quit) is a process that stopped on its own.
const (
	outcomeCompleted = "completed"
	outcomeLeft      = "left"
)

// serverCloseCauses are the Netcode DisconnectCause names of a session_closed event
// that the server caused. Any other cause (LocalClose, HeartbeatTimeout, TransportError,
// ProtocolError) or none at all is not a server-initiated close reason.
var serverCloseCauses = []string{"Kicked", "ServerDisconnect", "PeerClosed"}

func serverInitiatedCause(cause string) bool {
	for _, c := range serverCloseCauses {
		if strings.EqualFold(cause, c) {
			return true
		}
	}
	return false
}

// NotJudgedHere lists what this judge leaves to the harness and the server
// instruments (prereg 8.1, 9 and 6.1).
var NotJudgedHere = []string{
	"snapshot gap above 250 ms for non-dropped clients and for the dropped client outside its offline interval",
	"cut silence check (no snapshot reaches the dropped player inside the cut)",
	"leaked entities after the cell (/status entities - enemies_alive - players_online)",
	"server base-tick p99 and overruns",
	"host validity (P1-P7, host-guard events), firewall rule validity, server restart or deploy inside the cell",
}

// CoreIgnoredNote explains why the Pass and Reason of load.JudgeChurn are not used.
const CoreIgnoredNote = "load.JudgeChurn's own Pass/Reason are ignored: they fold in the loadtest run verdict and the " +
	"in-process churn verdict, which do not exist for a Unity cell. Only its per-sample match and comparison are used."

// ---------------------------------------------------------------- cells

// CellSpec is what a cell id fixes.
type CellSpec struct {
	ID string
	// Mode is the drop mode of the samples (load.ChurnAbrupt or load.ChurnGraceful),
	// empty for the control cell: no drop at all.
	Mode string
	// ExpectedKind is the kind of the hold_state line the cell's drops must produce.
	ExpectedKind string
	// Counted is false for the calibration cell: counts are produced, the verdict
	// is NOT_COUNTED.
	Counted bool
	// NeedsMinClean is true where the verdict needs the clean-sample floor.
	NeedsMinClean bool
	// FailOnReconnectFailed is true where a reconnect_failed event fails the cell.
	FailOnReconnectFailed bool
}

var cellSpecs = map[string]CellSpec{
	"u0":  {ID: "u0", Counted: true},
	"u1":  {ID: "u1", Mode: load.ChurnAbrupt, ExpectedKind: holdKind, Counted: true, NeedsMinClean: true, FailOnReconnectFailed: true},
	"u2":  {ID: "u2", Mode: load.ChurnGraceful, ExpectedKind: releaseKind, Counted: true, NeedsMinClean: true},
	"u3":  {ID: "u3", Mode: load.ChurnAbrupt, ExpectedKind: holdKind, Counted: true, NeedsMinClean: true},
	"cal": {ID: "cal", Mode: load.ChurnAbrupt, ExpectedKind: holdKind},
}

// SpecFor returns the spec of a cell id (u0, u1, u2, u3, cal).
func SpecFor(cell string) (CellSpec, bool) {
	s, ok := cellSpecs[cell]
	return s, ok
}

// ---------------------------------------------------------------- events

// Event is one TestLab event the adapter reads.
type Event struct {
	// Line is the 1-based line number in the events file.
	Line int    `json:"line"`
	Kind string `json:"kind"`
	// T is the event's "t" (realtimeSinceStartup, seconds), nil when absent.
	T *float64 `json:"t,omitempty"`
	// UTC is the event's wall clock: its own unix_ms or utc field, or derived from T
	// through the file's offset. Zero when neither exists. OwnClock says which.
	UTC      time.Time `json:"utc,omitzero"`
	OwnClock bool      `json:"own_clock,omitempty"`
	UserID   string    `json:"user_id,omitempty"`
	EntityID string    `json:"entity_id,omitempty"`
	Tick     *uint64   `json:"tick,omitempty"`
	X        *float64  `json:"x,omitempty"`
	Y        *float64  `json:"y,omitempty"`
	HP       *int      `json:"hp,omitempty"`
	// Present is the rejoin_state's "present" field, nil when absent.
	Present *bool `json:"present,omitempty"`
	// Keyframe is the rejoin_state's "keyframe" field, false when absent.
	Keyframe bool `json:"keyframe,omitempty"`
	// Cause and Reason are the session_closed event's "cause" (Netcode DisconnectCause
	// name) and "reason" fields; Outcome is the finish event's "outcome". Empty when
	// absent.
	Cause   string `json:"cause,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Outcome string `json:"outcome,omitempty"`
}

// EventFile is one parsed TestLab events file: one player process.
type EventFile struct {
	Path string
	// User is the file's user id: the user_id of its first in_world event, else the
	// first user_id of any event. Empty when the file carries none.
	User string
	// OtherUsers are further user ids seen in the file (a conflict, reported).
	OtherUsers []string
	Events     []*Event

	// Lines counts non-empty lines, NonJSON those that are not a JSON object with
	// the fields the adapter reads. Unknown counts events of a kind the adapter
	// does not read, by kind.
	Lines, NonJSON int
	Unknown        map[string]int

	// Anchors is the number of events that carry both a wall clock and t; OffsetMs
	// the median of unix_ms - t*1000 over them (nil when Anchors is 0).
	Anchors  int
	OffsetMs *float64

	offsets []float64
	users   map[string]bool
	anyUser string
}

type rawEvent struct {
	T          *float64    `json:"t"`
	Event      string      `json:"event"`
	UnixMS     *float64    `json:"unix_ms"`
	UTC        string      `json:"utc"`
	UserID     string      `json:"user_id"`
	EntityID   string      `json:"entity_id"`
	ID         string      `json:"id"`
	Tick       *float64    `json:"tick"`
	X          *float64    `json:"x"`
	Y          *float64    `json:"y"`
	HP         *float64    `json:"hp"`
	Present    *bool       `json:"present"`
	Keyframe   *bool       `json:"keyframe"`
	Generation *float64    `json:"generation"`
	Cause      looseString `json:"cause"`
	Reason     looseString `json:"reason"`
	Outcome    looseString `json:"outcome"`
}

// looseString reads a JSON string and ignores any other JSON value, so a field of an
// unexpected type never turns a whole event line into a non-JSON line.
type looseString string

func (s *looseString) UnmarshalJSON(b []byte) error {
	var v string
	if err := json.Unmarshal(b, &v); err == nil {
		*s = looseString(v)
	}
	return nil
}

func finite(p *float64) bool { return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) }

// ParseEvents reads a TestLab events file. Unknown events and non-JSON lines are
// counted and skipped.
func ParseEvents(r io.Reader, path string) (*EventFile, error) {
	f := &EventFile{Path: path, Unknown: map[string]int{}, users: map[string]bool{}}
	br := bufio.NewReaderSize(r, 64*1024)
	lineNo := 0
	for {
		raw, err := br.ReadString('\n')
		if raw != "" {
			lineNo++
			f.add(lineNo, raw)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return f, fmt.Errorf("read events: %w", err)
		}
	}
	f.finish()
	return f, nil
}

func (f *EventFile) add(lineNo int, raw string) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return
	}
	f.Lines++
	if !strings.HasPrefix(line, "{") {
		f.NonJSON++
		return
	}
	var r rawEvent
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		f.NonJSON++
		return
	}
	if r.UserID != "" {
		f.users[r.UserID] = true
		if f.anyUser == "" {
			f.anyUser = r.UserID
		}
	}
	e := &Event{
		Line: lineNo, Kind: r.Event, UserID: r.UserID, EntityID: r.EntityID, Present: r.Present,
		Cause: string(r.Cause), Reason: string(r.Reason), Outcome: string(r.Outcome),
	}
	if e.EntityID == "" {
		e.EntityID = r.ID
	}
	if finite(r.T) {
		t := *r.T
		e.T = &t
	}
	switch {
	case finite(r.UnixMS):
		e.UTC, e.OwnClock = time.UnixMicro(int64(math.Round(*r.UnixMS*1000))).UTC(), true
	case r.UTC != "":
		if at, err := time.Parse(time.RFC3339Nano, r.UTC); err == nil {
			e.UTC, e.OwnClock = at.UTC(), true
		}
	}
	if e.OwnClock && e.T != nil {
		f.offsets = append(f.offsets, float64(e.UTC.UnixMicro())/1000-*e.T*1000)
	}
	if finite(r.Tick) && *r.Tick >= 0 {
		v := uint64(*r.Tick)
		e.Tick = &v
	}
	if finite(r.X) {
		v := *r.X
		e.X = &v
	}
	if finite(r.Y) {
		v := *r.Y
		e.Y = &v
	}
	if finite(r.HP) {
		v := int(math.Round(*r.HP))
		e.HP = &v
	}
	if r.Keyframe != nil {
		e.Keyframe = *r.Keyframe
	}
	if !knownKinds[e.Kind] {
		f.Unknown[e.Kind]++
		return
	}
	f.Events = append(f.Events, e)
}

// finish derives the file's user and the wall clock of the events that have none.
func (f *EventFile) finish() {
	for _, e := range f.Events {
		if e.Kind == kindInWorld && e.UserID != "" {
			f.User = e.UserID
			break
		}
	}
	if f.User == "" {
		f.User = f.anyUser
	}
	for id := range f.users {
		if id != f.User {
			f.OtherUsers = append(f.OtherUsers, id)
		}
	}
	sort.Strings(f.OtherUsers)

	f.Anchors = len(f.offsets)
	if f.Anchors == 0 {
		return
	}
	sort.Float64s(f.offsets)
	mid := f.Anchors / 2
	off := f.offsets[mid]
	if f.Anchors%2 == 0 {
		off = (f.offsets[mid-1] + f.offsets[mid]) / 2
	}
	f.OffsetMs = &off
	for _, e := range f.Events {
		if !e.OwnClock && e.T != nil {
			e.UTC = time.UnixMicro(int64(math.Round((*e.T*1000 + off) * 1000))).UTC()
		}
	}
}

// OpenEvents reads the events file at path, gunzipping it when it is gzip (by
// content, whatever its name).
func OpenEvents(path string) (*EventFile, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open events: %w", err)
	}
	defer fh.Close()
	br := bufio.NewReader(fh)
	magic, _ := br.Peek(2)
	var r io.Reader = br
	if bytes.Equal(magic, []byte{0x1f, 0x8b}) {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("gunzip events: %w", err)
		}
		defer gz.Close()
		r = gz
	}
	f, err := ParseEvents(r, path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// DamageEvents is the rule-H event source: the server DAMAGE/HEAL events seen by
// observers and the ranges in which an observer saw each user.
type DamageEvents struct {
	Schema           string                               `json:"schema"`
	Events           []load.ChurnEvent                    `json:"events"`
	ObserverCoverage map[string][]load.ChurnCoverageRange `json:"observer_coverage,omitempty"`
}

// LoadDamageEvents reads a damage-events file and checks its schema.
func LoadDamageEvents(r io.Reader) (*DamageEvents, error) {
	var d DamageEvents
	if err := json.NewDecoder(r).Decode(&d); err != nil {
		return nil, fmt.Errorf("parse damage events: %w", err)
	}
	if d.Schema != DamageEventsSchema {
		return nil, fmt.Errorf("damage events schema %q, want %q", d.Schema, DamageEventsSchema)
	}
	return &d, nil
}

// ---------------------------------------------------------------- options

// Options are the judge inputs besides the files.
type Options struct {
	// Cell is u0, u1, u2, u3 or cal. RunID names the run in the output (default:
	// the cell).
	Cell  string
	RunID string
	// BaseHz is the server base tick rate, the unit of the Go judge's hold margin.
	BaseHz float64
	// MinClean is the floor of clean_pass samples (cells that need it).
	MinClean int
	// MaxUnevaluableShare is the largest share of attempted drops that may be
	// unevaluable.
	MaxUnevaluableShare float64
	// PreDropTolerance is the pre-drop tolerance of a clean sample, in world units
	// (prereg 6.2). It does not relax the restoration check.
	PreDropTolerance float64
	// Damage is the rule-H event source; nil means there is none.
	Damage *DamageEvents
}

// DefaultOptions returns the options of a cell with the documented defaults.
func DefaultOptions(cell string) Options {
	return Options{
		Cell: cell, BaseHz: DefaultBaseHz, MinClean: DefaultMinClean,
		MaxUnevaluableShare: DefaultMaxUnevaluableShare, PreDropTolerance: DefaultPreDropTolerance,
	}
}

func (o Options) validate() (CellSpec, error) {
	spec, ok := SpecFor(o.Cell)
	if !ok {
		return spec, fmt.Errorf("unknown cell %q (want u0, u1, u2, u3 or cal)", o.Cell)
	}
	if math.IsNaN(o.BaseHz) || math.IsInf(o.BaseHz, 0) || o.BaseHz <= 0 {
		return spec, errors.New("base Hz must be finite and positive")
	}
	if o.MinClean < 0 {
		return spec, errors.New("min clean must not be negative")
	}
	if math.IsNaN(o.MaxUnevaluableShare) || o.MaxUnevaluableShare < 0 || o.MaxUnevaluableShare > 1 {
		return spec, errors.New("max unevaluable share must lie in [0, 1]")
	}
	if math.IsNaN(o.PreDropTolerance) || math.IsInf(o.PreDropTolerance, 0) || o.PreDropTolerance < 0 {
		return spec, errors.New("pre-drop tolerance must be finite and not negative")
	}
	return spec, nil
}

// ---------------------------------------------------------------- output

// FileReport describes one events file in the output.
type FileReport struct {
	Path       string         `json:"path"`
	User       string         `json:"user_id,omitempty"`
	OtherUsers []string       `json:"other_user_ids,omitempty"`
	Lines      int            `json:"lines"`
	NonJSON    int            `json:"non_json_lines"`
	Events     int            `json:"events_read"`
	Unknown    map[string]int `json:"unknown_events,omitempty"`
	Anchors    int            `json:"clock_anchors"`
	OffsetMs   *float64       `json:"clock_offset_ms,omitempty"`
}

// LogReport describes what the server log held.
type LogReport struct {
	File           string         `json:"file,omitempty"`
	Lines          int            `json:"lines"`
	JSONLines      int            `json:"json_lines"`
	NonJSONLines   int            `json:"non_json_lines"`
	HoldStateLines int            `json:"hold_state_lines"`
	ByKind         map[string]int `json:"hold_state_by_kind"`
	Malformed      int            `json:"malformed_hold_state_lines"`
}

// SampleReport is the judgement of one injected drop.
type SampleReport struct {
	UserID     string    `json:"user_id"`
	EventsFile string    `json:"events_file"`
	EntityID   string    `json:"entity_id,omitempty"`
	DropUTC    time.Time `json:"drop_utc,omitzero"`
	JoinOKUTC  time.Time `json:"join_ok_utc,omitzero"`
	// Built is false for a drop the adapter could not turn into a sample (Reason
	// says why); such a drop never reached load.JudgeChurn.
	Built       bool     `json:"built"`
	JoinLanded  bool     `json:"join_event_seen"`
	Class       string   `json:"class"`
	Reason      string   `json:"reason,omitempty"`
	Miss        bool     `json:"miss,omitempty"`
	Kind        string   `json:"line_kind,omitempty"`
	HoldLine    int      `json:"hold_line,omitempty"`
	Candidates  int      `json:"candidates"`
	SameEntity  bool     `json:"same_entity"`
	DamagedBy   []string `json:"damaged_by,omitempty"`
	PreDropDist *float64 `json:"pre_drop_distance_units,omitempty"`
	Distance    *float64 `json:"distance_units,omitempty"`
	// RejoinAfterHold is true when no "reconnected, hold cancelled" line of the user
	// lies between the matched hold line and the join OK (+ slack).
	RejoinAfterHold bool              `json:"rejoin_after_hold,omitempty"`
	Record          load.SampleState  `json:"record"`
	Reference       *load.SampleState `json:"reference,omitempty"`
	After           load.SampleAfter  `json:"after"`

	EstimatedReattachTick *float64 `json:"estimated_reattach_tick,omitempty"`
	ExpectedObservedHP    *int     `json:"expected_observed_hp,omitempty"`
	ObserverCovered       bool     `json:"observer_covered,omitempty"`
	ObservedDamage        int      `json:"observed_damage,omitempty"`
	ObservedHealing       int      `json:"observed_healing,omitempty"`
	DamageDuringHold      int      `json:"damage_during_hold,omitempty"`
	BoundaryEvents        int      `json:"boundary_events,omitempty"`
	LineMinusDropMs       *float64 `json:"line_minus_drop_ms,omitempty"`
}

// Judgement is the verdict of one Unity cell.
type Judgement struct {
	Schema       string `json:"schema"`
	RunID        string `json:"run_id"`
	Cell         string `json:"cell"`
	Mode         string `json:"mode,omitempty"`
	ExpectedKind string `json:"expected_kind,omitempty"`
	Counted      bool   `json:"counted"`

	EventsFiles      []FileReport `json:"events_files"`
	FilesWithoutUser []string     `json:"files_without_user,omitempty"`
	Users            []string     `json:"users"`
	Log              LogReport    `json:"log"`
	EventSource      string       `json:"event_source"`
	DamageFile       string       `json:"damage_events_file,omitempty"`

	BaseHz              float64 `json:"base_hz"`
	MinClean            int     `json:"min_clean"`
	MaxUnevaluableShare float64 `json:"max_unevaluable_share"`
	PreDropTolerance    float64 `json:"pre_drop_tolerance_units"`
	PositionEpsilon     float64 `json:"position_epsilon_units"`
	MatchSlackSec       float64 `json:"match_slack_sec"`

	DropsAttempted int `json:"drops_attempted"`
	SamplesBuilt   int `json:"samples_built"`

	// Server lines of the run's users inside each user's run window (the final
	// teardown is excluded and counted in TeardownLinesExcluded).
	HoldLines             int `json:"hold_lines"`
	ReleaseLines          int `json:"release_lines"`
	HoldCancelledLines    int `json:"hold_cancelled_lines"`
	TeardownLinesExcluded int `json:"teardown_lines_excluded"`
	// UnwindowedUsers are users with no wall clock at all: their lines cannot be
	// windowed. UnwindowedLines counts the lines of those users.
	UnwindowedUsers []string `json:"unwindowed_users,omitempty"`
	UnwindowedLines int      `json:"unwindowed_lines,omitempty"`
	// LinesNotMatched counts hold_state lines inside the windows that no sample
	// matched (a drop the harness did not record, or a second line for one drop).
	LinesNotMatched int `json:"lines_not_matched_to_a_drop"`

	DropsWithPlannedLine int `json:"drops_with_planned_line"`
	RejoinsLanded        int `json:"rejoins_landed"`
	RejoinsAfterHold     int `json:"rejoins_after_hold"`
	ReconnectFailed      int `json:"reconnect_failed"`
	WrongKindLines       int `json:"wrong_kind_lines"`
	SameEntity           int `json:"same_entity"`
	SameEntityFailures   int `json:"same_entity_failures"`

	Clean               int            `json:"clean"`
	CleanPass           int            `json:"clean_pass"`
	CleanFail           int            `json:"clean_fail"`
	DamagedBeforeHold   int            `json:"damaged_before_hold"`
	DamagedRestored     int            `json:"damaged_restored"`
	DamagedNotRestored  int            `json:"damaged_not_restored"`
	ExplainedPostResume int            `json:"explained_post_resume_damage"`
	Miss                int            `json:"miss"`
	DamageDuringHold    int            `json:"damage_during_hold"`
	Unevaluable         int            `json:"unevaluable"`
	UnevaluableReasons  map[string]int `json:"unevaluable_reasons,omitempty"`
	UnevaluableShare    float64        `json:"unevaluable_share"`
	MaxPreDropDistance  float64        `json:"max_pre_drop_distance_units"`

	// ObserverUnplannedSessionClosed counts every session_closed outside every drop
	// interval of its client and before its teardown. ...ClientSide are those with a
	// client-side cause (INVALID); ...Fail the others (FAIL, prereg 8.2 as amended
	// 2026-12-25). ObserverUnplannedReconnectAttempt counts every such reconnect_attempt;
	// ...AfterClose those that follow an unplanned session_closed of the same client
	// with no reconnected in between: they are the client's recovery from that close
	// and are judged with it.
	ObserverUnplannedSessionClosed              int `json:"observer_unplanned_session_closed"`
	ObserverUnplannedSessionClosedClientSide    int `json:"observer_unplanned_session_closed_client_side"`
	ObserverUnplannedSessionClosedFail          int `json:"observer_unplanned_session_closed_fail"`
	ObserverUnplannedReconnectAttempt           int `json:"observer_unplanned_reconnect_attempt"`
	ObserverUnplannedReconnectAttemptAfterClose int `json:"observer_unplanned_reconnect_attempt_after_close"`
	// UnplannedSessionCloses lists every unplanned session_closed with its evidence.
	UnplannedSessionCloses []UnplannedClose `json:"unplanned_session_closes,omitempty"`
	TeardownEventsExcluded int              `json:"teardown_events_excluded"`
	// DropsWithoutRejoin names every attempted drop whose rejoin did not land: no
	// `reconnected` (abrupt) or no `in_world` of a relaunched process (graceful).
	DropsWithoutRejoin []string `json:"drops_without_rejoin,omitempty"`

	Samples []SampleReport `json:"samples"`

	Verdict          string   `json:"verdict"`
	VerdictIfCounted string   `json:"verdict_if_counted,omitempty"`
	Reasons          []string `json:"reasons,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	CorePassIgnored  string   `json:"core_pass_ignored"`
	NotJudgedHere    []string `json:"not_judged_here"`
}

// ---------------------------------------------------------------- sequences

// seqEv is one event of a user's sequence: the user's files, ordered, each in
// line order.
type seqEv struct {
	ev   *Event
	file int
	path string
}

// orderFiles orders one user's files: those with a wall clock by their first
// event, then those without in the order given. U2 relaunches give one file per
// process, written one after the other.
func orderFiles(files []*EventFile) []*EventFile {
	var with, without []*EventFile
	for _, f := range files {
		if firstUTC(f).IsZero() {
			without = append(without, f)
		} else {
			with = append(with, f)
		}
	}
	sort.SliceStable(with, func(i, j int) bool { return firstUTC(with[i]).Before(firstUTC(with[j])) })
	return append(with, without...)
}

func firstUTC(f *EventFile) time.Time {
	var first time.Time
	for _, e := range f.Events {
		if !e.UTC.IsZero() && (first.IsZero() || e.UTC.Before(first)) {
			first = e.UTC
		}
	}
	return first
}

func buildSeq(files []*EventFile) []seqEv {
	var seq []seqEv
	for i, f := range orderFiles(files) {
		for _, e := range f.Events {
			seq = append(seq, seqEv{ev: e, file: i, path: f.Path})
		}
	}
	return seq
}

// UnplannedClose is one session_closed of a client outside every drop interval of that
// client and before its teardown, with the evidence that decides FAIL or INVALID.
type UnplannedClose struct {
	User       string `json:"user"`
	EventsFile string `json:"events_file"`
	Line       int    `json:"line"`
	Cause      string `json:"cause,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// ServerReason is true when the close carries a server-initiated cause (Kicked,
	// ServerDisconnect, PeerClosed).
	ServerReason bool `json:"server_reason"`
	// ExitEvidence says how the client's process ended after the close ("error event",
	// "finish outcome=error", "no finish event"); empty when it did not end.
	ExitEvidence string `json:"exit_evidence,omitempty"`
	// ClientSide is true when there is no server reason and the process ended: the cell
	// is INVALID for attribution. Otherwise the close is a FAIL.
	ClientSide bool `json:"client_side"`
}

// classifyClose decides whether the unplanned session_closed at seq[i] has a client-side
// cause (prereg 8.2 as amended 2026-12-25): no server-initiated close reason, and the
// client's own process ended afterwards (an error event, a finish whose outcome is not
// completed or left, or the file ending with no finish) with no reconnected or in_world
// event in between. Only the close's own events file is read.
func classifyClose(user string, seq []seqEv, i int) UnplannedClose {
	e := seq[i].ev
	uc := UnplannedClose{
		User: user, EventsFile: seq[i].path, Line: e.Line, Cause: e.Cause, Reason: e.Reason,
		ServerReason: serverInitiatedCause(e.Cause),
	}
	uc.ExitEvidence = "no finish event"
scan:
	for k := i + 1; k < len(seq) && seq[k].file == seq[i].file; k++ {
		switch f := seq[k].ev; f.Kind {
		case kindReconnected, kindInWorld:
			uc.ExitEvidence = ""
			break scan
		case kindError:
			uc.ExitEvidence = "error event"
			break scan
		case kindFinish:
			if strings.EqualFold(f.Outcome, outcomeCompleted) || strings.EqualFold(f.Outcome, outcomeLeft) {
				uc.ExitEvidence = ""
			} else {
				uc.ExitEvidence = "finish outcome=" + orNone(f.Outcome)
			}
			break scan
		}
	}
	uc.ClientSide = !uc.ServerReason && uc.ExitEvidence != ""
	return uc
}

// ---------------------------------------------------------------- drops

// dropRec is one injected drop (one pre_drop_state) of one user.
type dropRec struct {
	user   string
	file   string
	idx    int       // index of the pre_drop_state in the user's sequence
	endIdx int       // last index of the drop's interval: the rejoin_state, else the event before the next drop
	endUTC time.Time // wall clock of that event, zero when it has none
	// unev is the adapter-level unevaluable reason; empty when the sample was built.
	unev       string
	joinLanded bool
	sample     load.ChurnSample
	coreIdx    int // index in the sample list sent to load.JudgeChurn, -1 when not sent
}

func completePreDrop(e *Event) bool {
	return e.EntityID != "" && e.Tick != nil && e.X != nil && e.Y != nil && e.HP != nil
}

// rejoinPresent reports whether a rejoin_state carries the entity.
func rejoinPresent(e *Event) bool {
	if e.EntityID == "" {
		return false
	}
	return e.Present == nil || *e.Present
}

func completeRejoin(e *Event) bool {
	if !rejoinPresent(e) {
		return true
	}
	return e.Tick != nil && e.X != nil && e.Y != nil && e.HP != nil
}

// buildDrops finds the injected drops of one user and builds their samples.
func buildDrops(user string, seq []seqEv, spec CellSpec) []*dropRec {
	var idxs []int
	for i, s := range seq {
		if s.ev.Kind == kindPreDrop {
			idxs = append(idxs, i)
		}
	}
	var out []*dropRec
	for n, di := range idxs {
		nd := len(seq)
		if n+1 < len(idxs) {
			nd = idxs[n+1]
		}
		pd := seq[di].ev
		d := &dropRec{user: user, file: seq[di].path, idx: di, endIdx: nd - 1, coreIdx: -1}
		out = append(out, d)

		attemptIdx, joinIdx, rejoinIdx := -1, -1, -1
		for i := di + 1; i < nd; i++ {
			e := seq[i].ev
			switch {
			case e.Kind == kindReconnectAttempt && attemptIdx < 0:
				attemptIdx = i
			case spec.Mode == load.ChurnAbrupt && e.Kind == kindReconnected && joinIdx < 0:
				joinIdx = i
			case spec.Mode == load.ChurnGraceful && e.Kind == kindInWorld && joinIdx < 0 && seq[i].file > seq[di].file:
				joinIdx = i
			}
		}
		for i := di + 1; i < nd; i++ {
			if seq[i].ev.Kind != kindRejoinState {
				continue
			}
			after := (joinIdx >= 0 && i > joinIdx) ||
				(joinIdx < 0 && (spec.Mode == load.ChurnAbrupt || seq[i].file > seq[di].file))
			if after {
				rejoinIdx = i
				break
			}
		}
		d.joinLanded = joinIdx >= 0
		if rejoinIdx >= 0 {
			d.endIdx = rejoinIdx
		}
		d.endUTC = seq[d.endIdx].ev.UTC

		s := load.ChurnSample{
			UserID: user, EntityID: pd.EntityID, Mode: spec.Mode, DropUTC: pd.UTC,
		}
		if pd.Tick != nil {
			s.Record.Tick = *pd.Tick
		}
		if pd.X != nil {
			s.Record.X = float32(*pd.X)
		}
		if pd.Y != nil {
			s.Record.Y = float32(*pd.Y)
		}
		if pd.HP != nil {
			s.Record.HP = *pd.HP
		}
		if attemptIdx >= 0 {
			s.RejoinAttemptUTC = seq[attemptIdx].ev.UTC
		}
		if joinIdx >= 0 {
			s.JoinOKUTC = seq[joinIdx].ev.UTC
		}

		var rs *Event
		if rejoinIdx >= 0 {
			rs = seq[rejoinIdx].ev
			if s.JoinOKUTC.IsZero() {
				s.JoinOKUTC = rs.UTC
			}
			if rejoinPresent(rs) && rs.Keyframe {
				s.After.OK, s.After.ID = true, rs.EntityID
			}
			if rs.Tick != nil {
				s.After.Tick = *rs.Tick
			}
			if s.After.OK && completeRejoin(rs) {
				s.After.X, s.After.Y, s.After.HP = float32(*rs.X), float32(*rs.Y), *rs.HP
			}
		}
		d.sample = s

		switch {
		case !completePreDrop(pd):
			d.unev = ReasonIncompletePreDrop
		case rs == nil && n+1 < len(idxs):
			d.unev = ReasonNextDropFirst
		case rs == nil:
			d.unev = ReasonNoRejoinState
		case !rs.Keyframe:
			d.unev = ReasonRejoinNotKeyframe
		case !completeRejoin(rs):
			d.unev = ReasonIncompleteRejoin
		case s.DropUTC.IsZero() || s.JoinOKUTC.IsZero():
			d.unev = ReasonNoWallClock
		}
	}
	return out
}

// ---------------------------------------------------------------- classification

// classified is a core-judged sample mapped onto the prereg class.
type classified struct {
	class  string
	reason string
	miss   bool
	// preDrop is the distance between the server's reference and the pre-drop
	// record, nil when there was no reference.
	preDrop *float64
}

func planarDistance(ax, ay, bx, by float32) float64 {
	return math.Hypot(float64(ax)-float64(bx), float64(ay)-float64(by))
}

// classify maps one sample of load.JudgeChurn onto the classes of prereg 6.2.
func classify(js load.JudgeSample, s load.ChurnSample, opt Options) classified {
	c := classified{class: js.Class, reason: js.Reason}
	if js.Reference != nil {
		d := planarDistance(js.Reference.X, js.Reference.Y, s.Record.X, s.Record.Y)
		c.preDrop = &d
	}
	switch js.Class {
	case ClassUnevaluable:
		return c
	case coreExplained, ClassExplained:
		c.class = ClassExplained
		return c
	}
	if js.Reference == nil {
		// An evaluable class always has a reference; fail closed if not.
		c.class, c.reason = ClassUnevaluable, "no_reference"
		return c
	}
	entityOK := s.After.OK && s.After.ID == s.EntityID
	positionOK := entityOK && planarDistance(s.After.X, s.After.Y, js.Reference.X, js.Reference.Y) <= restoreEpsilon
	hpOK := entityOK && s.After.HP == js.Reference.HP
	pass := entityOK && positionOK && hpOK

	// An hp difference with entity and position right, on a hold line: only server
	// DAMAGE/HEAL events after the reattach can excuse it. Without an event source
	// the damaged class cannot be evaluated (prereg 3 R3), and it is never a pass.
	if !pass && entityOK && positionOK && !hpOK && js.Kind == holdKind && opt.Damage == nil {
		c.class, c.reason = ClassUnevaluable, ReasonNoDamageEventSource
		return c
	}

	damaged := len(js.DamagedBy) > 0
	if damaged && len(js.DamagedBy) == 1 && js.DamagedBy[0] == "position" &&
		c.preDrop != nil && *c.preDrop <= opt.PreDropTolerance {
		// Prereg 6.2 "Clean": hp equals the pre-drop hp and the position matches
		// within the pre-drop tolerance. The restoration check stays at 0.01 units.
		damaged = false
	}
	switch {
	case !damaged && pass:
		c.class = ClassCleanPass
	case !damaged:
		c.class = ClassCleanFail
	case pass:
		c.class = ClassDamagedRestored
	default:
		c.class = ClassDamagedNotRestored
	}
	c.miss = !pass
	return c
}

// ---------------------------------------------------------------- judging

// lineWindow is the span of a user's run in which server lines count.
type lineWindow struct {
	from, to time.Time
	bounded  bool
}

func (w lineWindow) contains(t time.Time) bool {
	return !w.bounded || (!t.Before(w.from) && !t.After(w.to))
}

// userWindow is [first event - slack, teardown start]: the final teardown (the
// leave the harness orders at the end of the run) is excluded from the line
// counts. tearIdx is the index of the first teardown event, -1 when none.
func userWindow(seq []seqEv, tearIdx int) lineWindow {
	var first, last time.Time
	for _, s := range seq {
		u := s.ev.UTC
		if u.IsZero() {
			continue
		}
		if first.IsZero() || u.Before(first) {
			first = u
		}
		if last.IsZero() || u.After(last) {
			last = u
		}
	}
	if first.IsZero() {
		return lineWindow{}
	}
	to := last
	if tearIdx >= 0 && !seq[tearIdx].ev.UTC.IsZero() {
		to = seq[tearIdx].ev.UTC
	}
	return lineWindow{from: first.Add(-matchSlack), to: to, bounded: true}
}

// teardownStart returns the index of the first quit_requested or finish event
// after the last drop interval of the sequence (the end-of-run leave), -1 when
// there is none.
func teardownStart(seq []seqEv, drops []*dropRec) int {
	after := -1
	for _, d := range drops {
		if d.endIdx > after {
			after = d.endIdx
		}
	}
	for i := after + 1; i < len(seq); i++ {
		if k := seq[i].ev.Kind; k == kindQuitRequested || k == kindFinish {
			return i
		}
	}
	return -1
}

func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// Judge judges one Unity cell: the events files of its players against the game
// server's hold_state log.
func Judge(files []*EventFile, log *load.HoldStateLog, opt Options) (*Judgement, error) {
	spec, err := opt.validate()
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("no events files")
	}
	if log == nil {
		return nil, errors.New("no log")
	}
	runID := opt.RunID
	if runID == "" {
		runID = opt.Cell
	}
	j := &Judgement{
		Schema: Schema, RunID: runID, Cell: spec.ID, Mode: spec.Mode, ExpectedKind: spec.ExpectedKind, Counted: spec.Counted,
		EventSource: "none",
		BaseHz:      opt.BaseHz, MinClean: opt.MinClean, MaxUnevaluableShare: opt.MaxUnevaluableShare,
		PreDropTolerance: opt.PreDropTolerance, PositionEpsilon: restoreEpsilon, MatchSlackSec: matchSlack.Seconds(),
		CorePassIgnored: CoreIgnoredNote, NotJudgedHere: append([]string(nil), NotJudgedHere...),
		Log: LogReport{
			Lines: log.Total, JSONLines: log.JSON, NonJSONLines: log.NonJSON, HoldStateLines: len(log.Lines),
			ByKind: map[string]int{}, Malformed: log.Malformed,
		},
	}
	if opt.Damage != nil {
		j.EventSource = opt.Damage.Schema
	}
	for _, h := range log.Lines {
		j.Log.ByKind[h.Kind]++
	}

	byUser := map[string][]*EventFile{}
	for _, f := range files {
		fr := FileReport{
			Path: f.Path, User: f.User, OtherUsers: f.OtherUsers, Lines: f.Lines, NonJSON: f.NonJSON,
			Events: len(f.Events), Anchors: f.Anchors, OffsetMs: f.OffsetMs,
		}
		if len(f.Unknown) > 0 {
			fr.Unknown = f.Unknown
		}
		j.EventsFiles = append(j.EventsFiles, fr)
		if f.User == "" {
			j.FilesWithoutUser = append(j.FilesWithoutUser, f.Path)
			continue
		}
		byUser[f.User] = append(byUser[f.User], f)
	}
	j.Users = make([]string, 0, len(byUser))
	for u := range byUser {
		j.Users = append(j.Users, u)
	}
	sort.Strings(j.Users)

	// Per user: sequence, drops, unplanned events, line window.
	var drops []*dropRec
	windows := map[string]lineWindow{}
	for _, user := range j.Users {
		seq := buildSeq(byUser[user])
		var ud []*dropRec
		if spec.Mode == "" {
			for _, s := range seq {
				if s.ev.Kind == kindPreDrop {
					j.DropsAttempted++
				}
			}
		} else {
			ud = buildDrops(user, seq, spec)
			j.DropsAttempted += len(ud)
			drops = append(drops, ud...)
		}
		tear := teardownStart(seq, ud)
		windows[user] = userWindow(seq, tear)
		// afterClose is true from an unplanned session_closed of this client until its
		// next reconnected (or the in_world of a relaunched process): a reconnect_attempt
		// in that span is the client's own recovery from the close.
		afterClose := false
		for i, s := range seq {
			switch s.ev.Kind {
			case kindReconnected, kindInWorld:
				afterClose = false
			case kindReconnectFailed:
				j.ReconnectFailed++
			case kindSessionClosed, kindReconnectAttempt:
				planned := false
				for _, d := range ud {
					if i >= d.idx && i <= d.endIdx {
						planned = true
						break
					}
				}
				switch {
				case planned:
				case tear >= 0 && i >= tear:
					j.TeardownEventsExcluded++
				case s.ev.Kind == kindSessionClosed:
					j.ObserverUnplannedSessionClosed++
					uc := classifyClose(user, seq, i)
					if uc.ClientSide {
						j.ObserverUnplannedSessionClosedClientSide++
					} else {
						j.ObserverUnplannedSessionClosedFail++
					}
					j.UnplannedSessionCloses = append(j.UnplannedSessionCloses, uc)
					afterClose = true
				default:
					j.ObserverUnplannedReconnectAttempt++
					if afterClose {
						j.ObserverUnplannedReconnectAttemptAfterClose++
					}
				}
			}
		}
	}

	// Build the churn result of the samples the adapter could build and judge it
	// with the Go judge.
	var samples []load.ChurnSample
	for _, d := range drops {
		if d.unev != "" {
			continue
		}
		d.coreIdx = len(samples)
		samples = append(samples, d.sample)
	}
	j.SamplesBuilt = len(samples)
	stats := &load.ChurnStats{Mode: spec.Mode, Drops: len(samples), Samples: samples, Pass: true}
	if opt.Damage != nil {
		stats.EventsSchema = DamageEventsSchema
		stats.Events = opt.Damage.Events
		stats.ObserverCoverage = opt.Damage.ObserverCoverage
	}
	core, err := load.JudgeChurn(&load.Result{RunID: runID, Churn: stats}, log, opt.BaseHz)
	if err != nil {
		return nil, fmt.Errorf("judge: %w", err)
	}

	lineByNo := make(map[int]load.HoldStateLine, len(log.Lines))
	for _, h := range log.Lines {
		lineByNo[h.LineNo] = h
	}
	matched := map[int]bool{}

	for _, d := range drops {
		sr := SampleReport{
			UserID: d.user, EventsFile: d.file, EntityID: d.sample.EntityID, DropUTC: d.sample.DropUTC,
			JoinOKUTC: d.sample.JoinOKUTC, Built: d.unev == "", JoinLanded: d.joinLanded,
			Record: d.sample.Record, After: d.sample.After,
		}
		if d.joinLanded {
			j.RejoinsLanded++
		} else {
			j.DropsWithoutRejoin = append(j.DropsWithoutRejoin, dropName(d))
		}
		if d.unev != "" {
			sr.Class, sr.Reason = ClassUnevaluable, d.unev
			j.countUnevaluable(d.unev)
			// The drop may still have reached the server as the planned line: count it
			// (it never reached the Go judge, so look for the line here).
			cands := plannedLines(log, d, spec.ExpectedKind)
			sr.Candidates = len(cands)
			if len(cands) > 0 {
				j.DropsWithPlannedLine++
				sr.Kind = spec.ExpectedKind
				for _, h := range cands {
					matched[h.LineNo] = true
				}
				if len(cands) == 1 {
					sr.HoldLine = cands[0].LineNo
				}
			}
			j.Samples = append(j.Samples, sr)
			continue
		}
		js := core.Judged[d.coreIdx]
		c := classify(js, d.sample, opt)
		sr.Class, sr.Reason, sr.Miss = c.class, c.reason, c.miss
		sr.Kind, sr.HoldLine, sr.Candidates = js.Kind, js.HoldLine, js.Candidates
		sr.DamagedBy, sr.Reference, sr.Distance = js.DamagedBy, js.Reference, js.Distance
		sr.PreDropDist = c.preDrop
		sr.EstimatedReattachTick, sr.ExpectedObservedHP = js.EstimatedReattachTick, js.ExpectedObservedHP
		sr.ObserverCovered, sr.ObservedDamage, sr.ObservedHealing = js.ObserverCovered, js.ObservedDamage, js.ObservedHealing
		sr.DamageDuringHold, sr.BoundaryEvents, sr.LineMinusDropMs = js.DamageDuringHold, js.BoundaryEvents, js.LineMinusDropMs
		sr.SameEntity = d.sample.After.OK && d.sample.After.ID == d.sample.EntityID
		if c.preDrop != nil && *c.preDrop > j.MaxPreDropDistance {
			j.MaxPreDropDistance = round6(*c.preDrop)
		}
		j.DamageDuringHold += js.DamageDuringHold

		if sr.SameEntity {
			j.SameEntity++
		} else {
			j.SameEntityFailures++
		}
		if js.HoldLine != 0 {
			matched[js.HoldLine] = true
		}
		if js.Kind != "" {
			if js.Kind == spec.ExpectedKind {
				j.DropsWithPlannedLine++
			} else {
				j.WrongKindLines++
			}
		}
		if spec.Mode == load.ChurnAbrupt && js.Kind == holdKind {
			if h, ok := lineByNo[js.HoldLine]; ok && !holdCancelled(log, h, d.sample.JoinOKUTC) {
				sr.RejoinAfterHold = true
				j.RejoinsAfterHold++
			}
		}

		switch c.class {
		case ClassCleanPass:
			j.CleanPass++
		case ClassCleanFail:
			j.CleanFail++
		case ClassDamagedRestored:
			j.DamagedRestored++
		case ClassDamagedNotRestored:
			j.DamagedNotRestored++
		case ClassExplained:
			j.ExplainedPostResume++
		case ClassUnevaluable:
			j.countUnevaluable(c.reason)
		}
		if c.miss {
			j.Miss++
		}
		j.Samples = append(j.Samples, sr)
	}
	j.Clean = j.CleanPass + j.CleanFail
	j.DamagedBeforeHold = j.DamagedRestored + j.DamagedNotRestored
	if j.DropsAttempted > 0 {
		j.UnevaluableShare = round6(float64(j.Unevaluable) / float64(j.DropsAttempted))
	}

	// Server lines of the run's users, inside each user's window.
	inRun := map[string]bool{}
	for _, u := range j.Users {
		inRun[u] = true
	}
	unwindowed := map[string]bool{}
	for _, h := range log.Lines {
		if !inRun[h.UserID] {
			continue
		}
		w := windows[h.UserID]
		if !w.bounded {
			unwindowed[h.UserID] = true
			j.UnwindowedLines++
			continue
		}
		if !w.contains(h.TS) {
			if h.TS.After(w.to) {
				j.TeardownLinesExcluded++
			}
			continue
		}
		switch h.Kind {
		case holdKind:
			j.HoldLines++
		case releaseKind:
			j.ReleaseLines++
		}
		if !matched[h.LineNo] {
			j.LinesNotMatched++
		}
	}
	for _, r := range log.Reconnects {
		if !inRun[r.UserID] {
			continue
		}
		if w := windows[r.UserID]; w.contains(r.TS) {
			j.HoldCancelledLines++
		}
	}
	for u := range unwindowed {
		j.UnwindowedUsers = append(j.UnwindowedUsers, u)
	}
	sort.Strings(j.UnwindowedUsers)

	j.decide(spec, opt)
	return j, nil
}

func (j *Judgement) countUnevaluable(reason string) {
	j.Unevaluable++
	if j.UnevaluableReasons == nil {
		j.UnevaluableReasons = map[string]int{}
	}
	j.UnevaluableReasons[reason]++
}

// plannedLines returns the hold_state lines of the expected kind that belong to a
// drop the adapter could not turn into a sample: the user's lines inside
// [drop - slack, end of the drop's interval + slack] whose tick is not older than
// the pre-drop record. Zero when the drop or its interval has no wall clock.
func plannedLines(log *load.HoldStateLog, d *dropRec, kind string) []load.HoldStateLine {
	if d.sample.DropUTC.IsZero() || d.endUTC.IsZero() {
		return nil
	}
	from, to := d.sample.DropUTC.Add(-matchSlack), d.endUTC.Add(matchSlack)
	var out []load.HoldStateLine
	for _, h := range log.Lines {
		if h.UserID != d.user || h.Kind != kind || h.TS.Before(from) || h.TS.After(to) || h.Tick < d.sample.Record.Tick {
			continue
		}
		out = append(out, h)
	}
	return out
}

// holdCancelled reports whether the log holds a "reconnected, hold cancelled"
// line of the hold line's user between the hold line and the join OK (+ slack).
func holdCancelled(log *load.HoldStateLog, h load.HoldStateLine, joinOK time.Time) bool {
	to := joinOK.Add(matchSlack)
	for _, r := range log.Reconnects {
		if r.UserID == h.UserID && r.LineNo > h.LineNo && !r.TS.Before(h.TS) && !r.TS.After(to) {
			return true
		}
	}
	return false
}

// decide applies the continuity part of prereg 8.2 and fills Verdict and Reasons.
func (j *Judgement) decide(spec CellSpec, opt Options) {
	var invalid, fail, inc []string
	if spec.Mode == "" {
		// U0, the control: nothing may happen to the players.
		if j.DropsAttempted > 0 {
			fail = append(fail, fmt.Sprintf("control cell injected %d drop(s) (pre_drop_state events)", j.DropsAttempted))
		}
		if n := j.HoldLines + j.ReleaseLines; n > 0 {
			fail = append(fail, fmt.Sprintf("%d hold_state line(s) of the run's users inside the run window (hold %d, release %d)", n, j.HoldLines, j.ReleaseLines))
		}
		inv, fl := j.unplannedReasons("on a control client", "on a control client (it reconnected on its own)")
		invalid, fail = append(invalid, inv...), append(fail, fl...)
		if j.UnwindowedLines > 0 {
			inc = append(inc, fmt.Sprintf("%d hold_state line(s) of user(s) %s cannot be windowed (no wall clock in their events), so the control's silence is unproven",
				j.UnwindowedLines, strings.Join(j.UnwindowedUsers, ", ")))
		}
	} else {
		if j.Miss > 0 {
			fail = append(fail, fmt.Sprintf("MISS %d (clean_fail %d, damaged_not_restored %d)", j.Miss, j.CleanFail, j.DamagedNotRestored))
		}
		if j.SameEntityFailures > 0 {
			fail = append(fail, fmt.Sprintf("%d rejoin(s) did not resume the same entity", j.SameEntityFailures))
		}
		if j.RejoinsAfterHold > 0 {
			fail = append(fail, fmt.Sprintf("%d rejoin(s) after the hold (no \"reconnected, hold cancelled\" line between the hold line and the join OK)", j.RejoinsAfterHold))
		}
		if spec.FailOnReconnectFailed && j.ReconnectFailed > 0 {
			fail = append(fail, fmt.Sprintf("%d reconnect_failed event(s)", j.ReconnectFailed))
		}
		if j.WrongKindLines > 0 {
			fail = append(fail, fmt.Sprintf("%d hold_state line(s) of the wrong kind (want %s)", j.WrongKindLines, spec.ExpectedKind))
		}
		inv, fl := j.unplannedReasons("outside a drop interval of the same client", "outside a drop interval of the same client")
		invalid, fail = append(invalid, inv...), append(fail, fl...)
		if n := len(j.DropsWithoutRejoin); n > 0 {
			fail = append(fail, fmt.Sprintf("%d of %d attempted drop(s) had no rejoin (%s): %s",
				n, j.DropsAttempted, rejoinWord(spec.Mode), nameList(j.DropsWithoutRejoin, 5)))
		}
		if j.DamageDuringHold > 0 {
			fail = append(fail, fmt.Sprintf("%d damage event(s) during the hold", j.DamageDuringHold))
		}
		switch {
		case j.DropsAttempted == 0:
			inc = append(inc, "no drop attempted (no pre_drop_state event)")
		default:
			if j.DropsWithPlannedLine < j.DropsAttempted {
				inc = append(inc, fmt.Sprintf("%d of %d attempted drop(s) reached the server as the planned %s line", j.DropsWithPlannedLine, j.DropsAttempted, spec.ExpectedKind))
			}
			if j.UnevaluableShare > opt.MaxUnevaluableShare {
				inc = append(inc, fmt.Sprintf("unevaluable %d of %d attempted drops (%.1f%% > %.1f%%): %s",
					j.Unevaluable, j.DropsAttempted, j.UnevaluableShare*100, opt.MaxUnevaluableShare*100, reasonSummary(j.UnevaluableReasons)))
			}
		}
		if spec.NeedsMinClean && j.CleanPass < opt.MinClean {
			inc = append(inc, fmt.Sprintf("%d clean_pass sample(s), fewer than %d", j.CleanPass, opt.MinClean))
		}
	}
	if len(j.FilesWithoutUser) > 0 {
		inc = append(inc, fmt.Sprintf("%d events file(s) carry no user id and were not judged: %s", len(j.FilesWithoutUser), strings.Join(j.FilesWithoutUser, ", ")))
	}
	if len(j.Users) == 0 {
		inc = append(inc, "no events file with a user id")
	}
	if j.Log.Malformed > 0 {
		inc = append(inc, fmt.Sprintf("%d hold_state line(s) in the log do not parse; one could have been a sample's line", j.Log.Malformed))
	}
	if j.LinesNotMatched > 0 {
		j.Warnings = append(j.Warnings, fmt.Sprintf("%d hold_state line(s) of the run's users inside the run window matched no drop (an unrecorded drop, or a second line for one drop)", j.LinesNotMatched))
	}
	for _, f := range j.EventsFiles {
		if len(f.OtherUsers) > 0 {
			j.Warnings = append(j.Warnings, fmt.Sprintf("%s: user ids %s seen besides %s; the file is judged as %s", f.Path, strings.Join(f.OtherUsers, ", "), f.User, f.User))
		}
		if f.Anchors == 0 && f.Events > 0 {
			j.Warnings = append(j.Warnings, fmt.Sprintf("%s: no event carries both a wall clock and t; its events have no UTC", f.Path))
		}
	}

	j.Reasons = append(append(append([]string(nil), invalid...), fail...), inc...)
	switch {
	case len(invalid) > 0:
		j.VerdictIfCounted = VerdictInvalid
	case len(fail) > 0:
		j.VerdictIfCounted = VerdictFail
	case len(inc) > 0:
		j.VerdictIfCounted = VerdictInconclusive
	default:
		j.VerdictIfCounted = VerdictPass
	}
	if spec.Counted {
		j.Verdict = j.VerdictIfCounted
		j.VerdictIfCounted = ""
		return
	}
	j.Verdict = VerdictNotCounted
}

// unplannedReasons turns the unplanned session_closed and reconnect_attempt counts into
// reasons (prereg 6.1 and 8.2 as amended 2026-12-25). A session_closed without a
// client-side cause fails the cell; one with a client-side cause makes it INVALID. A
// reconnect_attempt that follows such a close is judged with it and adds no reason; any
// other reconnect_attempt is INVALID. where and attemptWhere place the events in the text.
func (j *Judgement) unplannedReasons(where, attemptWhere string) (invalid, fail []string) {
	if n := j.ObserverUnplannedSessionClosedFail; n > 0 {
		fail = append(fail, fmt.Sprintf("%d unplanned session_closed event(s) without a client-side cause (non-dropped client disturbed, prereg 8.2 as amended 2026-12-25) %s: %s",
			n, where, closeNames(j.UnplannedSessionCloses, false)))
	}
	if n := j.ObserverUnplannedSessionClosedClientSide; n > 0 {
		invalid = append(invalid, fmt.Sprintf("invalid for attribution: %d unplanned session_closed event(s) with a client-side cause (no server close reason and the client process ended, prereg 8.2 as amended 2026-12-25) %s: %s",
			n, where, closeNames(j.UnplannedSessionCloses, true)))
	}
	if n := j.ObserverUnplannedReconnectAttempt - j.ObserverUnplannedReconnectAttemptAfterClose; n > 0 {
		invalid = append(invalid, fmt.Sprintf("invalid for attribution: %d unplanned reconnect_attempt event(s) %s", n, attemptWhere))
	}
	return invalid, fail
}

// closeNames names up to 5 unplanned closes whose ClientSide equals clientSide.
func closeNames(cs []UnplannedClose, clientSide bool) string {
	var names []string
	for _, c := range cs {
		if c.ClientSide != clientSide {
			continue
		}
		n := fmt.Sprintf("%s %s:%d cause=%s", c.User, c.EventsFile, c.Line, orNone(c.Cause))
		if c.ExitEvidence != "" {
			n += " (" + c.ExitEvidence + ")"
		}
		names = append(names, n)
	}
	return nameList(names, 5)
}

func reasonSummary(m map[string]int) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%d", k, m[k])
	}
	return strings.Join(parts, ", ")
}

// rejoinWord names what a landed rejoin is in a cell mode.
func rejoinWord(mode string) string {
	if mode == load.ChurnGraceful {
		return "no in_world event of a relaunched process"
	}
	return "no reconnected event"
}

// dropName names one attempted drop in a reason: its user, wall clock and file.
func dropName(d *dropRec) string {
	at := "no wall clock"
	if !d.sample.DropUTC.IsZero() {
		at = d.sample.DropUTC.UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("%s at %s in %s", d.user, at, d.file)
}

// nameList joins up to max names and counts the rest.
func nameList(names []string, max int) string {
	if len(names) <= max {
		return strings.Join(names, "; ")
	}
	return fmt.Sprintf("%s; and %d more", strings.Join(names[:max], "; "), len(names)-max)
}

// ExitCode is the process exit code of a verdict: 0 for PASS and NOT_COUNTED, 3
// for FAIL, INVALID and INCONCLUSIVE.
func (j *Judgement) ExitCode() int {
	if j.Verdict == VerdictPass || j.Verdict == VerdictNotCounted {
		return 0
	}
	return 3
}

// WriteSummary prints the human summary of a judgement.
func WriteSummary(w io.Writer, j *Judgement) {
	fmt.Fprintf(w, "--- churnjudge-unity (run %s, cell %s, mode=%s, expected line kind=%s) ---\n", j.RunID, j.Cell, orNone(j.Mode), orNone(j.ExpectedKind))
	fmt.Fprintf(w, "  events files %d (users %s)   log: %d lines (%d JSON, %d non-JSON), hold_state %d (%s), malformed %d\n",
		len(j.EventsFiles), orNone(strings.Join(j.Users, ", ")), j.Log.Lines, j.Log.JSONLines, j.Log.NonJSONLines,
		j.Log.HoldStateLines, reasonSummary(j.Log.ByKind), j.Log.Malformed)
	fmt.Fprintf(w, "  event source (rule H): %s\n", j.EventSource)
	fmt.Fprintf(w, "  drops attempted %d   samples built %d   planned line %d   rejoins landed %d   after hold %d   reconnect_failed %d   wrong kind %d\n",
		j.DropsAttempted, j.SamplesBuilt, j.DropsWithPlannedLine, j.RejoinsLanded, j.RejoinsAfterHold, j.ReconnectFailed, j.WrongKindLines)
	fmt.Fprintf(w, "  server lines in the run window: hold %d, release %d, hold cancelled %d   teardown lines excluded %d   not matched to a drop %d\n",
		j.HoldLines, j.ReleaseLines, j.HoldCancelledLines, j.TeardownLinesExcluded, j.LinesNotMatched)
	fmt.Fprintf(w, "  same entity %d/%d   clean pass %d/%d   damaged_before_hold %d (restored %d / not restored %d)   explained %d   MISS %d   unevaluable %d (%s, %.1f%%)\n",
		j.SameEntity, j.SameEntity+j.SameEntityFailures, j.CleanPass, j.Clean, j.DamagedBeforeHold, j.DamagedRestored, j.DamagedNotRestored,
		j.ExplainedPostResume, j.Miss, j.Unevaluable, reasonSummary(j.UnevaluableReasons), j.UnevaluableShare*100)
	fmt.Fprintf(w, "  unplanned session_closed %d (client-side cause %d, without %d), reconnect_attempt %d (after a close %d) (teardown events excluded %d)   max pre-drop distance %.3f units (tolerance %.1f)\n",
		j.ObserverUnplannedSessionClosed, j.ObserverUnplannedSessionClosedClientSide, j.ObserverUnplannedSessionClosedFail,
		j.ObserverUnplannedReconnectAttempt, j.ObserverUnplannedReconnectAttemptAfterClose, j.TeardownEventsExcluded, j.MaxPreDropDistance, j.PreDropTolerance)
	for i, c := range j.UnplannedSessionCloses {
		if i >= 10 {
			break
		}
		fmt.Fprintf(w, "  unplanned session_closed: %s %s:%d cause=%s reason=%s client_side=%t exit=%s\n",
			c.User, c.EventsFile, c.Line, orNone(c.Cause), orNone(c.Reason), c.ClientSide, orNone(c.ExitEvidence))
	}
	for _, p := range j.FilesWithoutUser {
		fmt.Fprintf(w, "  input error: events file without user id: %s\n", p)
	}
	shown := 0
	for _, s := range j.Samples {
		if s.Class == ClassCleanPass || s.Class == ClassDamagedRestored || shown >= 10 {
			continue
		}
		shown++
		fmt.Fprintf(w, "  %s: %s %s record %s reference %s after %s\n", s.Class, s.UserID, s.Reason, stateText(s.Record), refText(s.Reference), afterText(s.After))
	}
	for _, m := range j.Warnings {
		fmt.Fprintf(w, "  warning: %s\n", m)
	}
	for _, m := range j.NotJudgedHere {
		fmt.Fprintf(w, "  not judged here: %s\n", m)
	}
	switch {
	case j.Verdict == VerdictNotCounted:
		fmt.Fprintf(w, "  CHURNJUDGE-UNITY NOT_COUNTED (calibration; would be %s)", j.VerdictIfCounted)
	default:
		fmt.Fprintf(w, "  CHURNJUDGE-UNITY %s", j.Verdict)
	}
	if len(j.Reasons) > 0 {
		fmt.Fprintf(w, ": %s", strings.Join(j.Reasons, "; "))
	}
	fmt.Fprintln(w)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func stateText(s load.SampleState) string {
	return fmt.Sprintf("hp %d at (%g, %g) tick %d", s.HP, s.X, s.Y, s.Tick)
}

func refText(s *load.SampleState) string {
	if s == nil {
		return "none"
	}
	return stateText(*s)
}

func afterText(a load.SampleAfter) string {
	if !a.OK {
		return fmt.Sprintf("absent (keyframe tick %d)", a.Tick)
	}
	return fmt.Sprintf("%s hp %d at (%g, %g) tick %d", a.ID, a.HP, a.X, a.Y, a.Tick)
}
