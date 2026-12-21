package load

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
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// churnjudge: the G5 continuity verdict of a churn run.
//
// A churn run cannot prove, from the client side, what state the server held a
// dropped entity in: until the server's dead-link check fires the entity is a live
// player that enemies can hit, and nothing the bots see is the state at the
// instant the server marked it Linkdead (#546). The game server logs that state
// itself, once per drop, through its ILogger:
//
//	Player {UserId} hold_state kind={hold|release} tick={Tick} x={X} y={Y} hp={Hp}
//
// kind=hold for a non-graceful disconnect (the hold window starts), kind=release
// for a graceful leave (save and release at once); tick is the server's base tick
// at capture, x and y are float32 rendered round-trip ("R"), hp an int, all read
// in the same world update that sets Linkdead. An entity the server could not
// resolve logs x=NaN y=NaN hp=-1. In production the console logger writes JSON
// lines {"ts": "...", "level": "INFO", "category": "...", "msg": "<rendered>"}.
//
// JudgeChurn matches each sample in result.json (ChurnStats.Samples) with that
// line and compares the rejoin's first keyframe with it, exactly:
//
//   - Match: the line's user is the sample's user, its ts lies in
//     [drop - churnJudgeSlack, join OK + churnJudgeSlack] (generator and server
//     wall clocks, which must agree within the slack), and its tick lies in
//     [record tick, first keyframe tick] (both server base ticks, so this bound
//     needs no clock agreement and keeps the end-of-run teardown line of the
//     same bot, which lands within the slack after its last rejoin, out).
//     Per-user drop cycles are at least a minute apart at the documented churn
//     settings (25 bots, one drop every 3 s fleet-wide: a given bot every 75 s),
//     far wider than one cycle's window. A sample matched by more than one line
//     is unevaluable (ambiguous); one matched by none is unevaluable
//     (no_hold_line), which is what a rejoin that superseded a link the server
//     had not found dead yet looks like (the server skips the hold and logs no
//     line).
//   - Reference: the line's state. damaged_before_hold when the reference
//     differs from the bot's at-rest record (hp, or position farther than
//     positionEpsilon) or the bot saw its own entity change before dropping.
//   - Comparison: same entity (after.id == record.id), position within
//     positionEpsilon (float32 round trip), hp equal. Clean samples count as
//     continuity pass or fail; damaged samples as restored or not restored, never
//     as passes, and a damaged sample not restored is a continuity failure.
//   - Unevaluable: quiesce_timeout, no_hold_line, ambiguous,
//     hold_line_unresolved, no_timestamps.
//
// PASS only when result.json's loadtest verdict is present and not INVALID, its
// in-process churn verdict passed, every drop
// has a sample, every sample is evaluable, every clean sample passes, every
// damaged sample is restored, there is at least one clean sample, and no
// hold_state line in the log was malformed.

const (
	// ChurnJudgeSchema versions the churnjudge verdict file. Event-assisted
	// fields/classes are additive; old results retain their v1 behaviour.
	ChurnJudgeSchema = "rpg-mmo.churnjudge/v1"

	// churnJudgeSlack widens a sample's [drop, join OK] window on both sides when
	// matching hold_state lines by their ts: it absorbs the wall-clock difference
	// between the generator host and the server host (NTP-synchronised hosts agree
	// to well under that) and logging latency.
	churnJudgeSlack = 2 * time.Second
)

// Sample classes.
const (
	judgeCleanPass          = "clean_pass"
	judgeCleanFail          = "clean_fail"
	judgeDamagedRestored    = "damaged_restored"
	judgeDamagedNotRestored = "damaged_not_restored"
	judgeUnevaluable        = "unevaluable"
	judgeExplainedDamage    = "explained_by_post_resume_damage"
)

// Unevaluable reasons.
const (
	unevalQuiesceTimeout  = "quiesce_timeout"
	unevalNoHoldLine      = "no_hold_line"
	unevalAmbiguous       = "ambiguous"
	unevalUnresolvedLine  = "hold_line_unresolved"
	unevalNoTimestamps    = "no_timestamps"
	holdKindHold          = "hold"
	holdKindRelease       = "release"
	holdStateMarker       = " hold_state "
	maxMalformedHoldLines = 5
)

// holdStateRe parses the rendered message of the server's hold_state line.
var holdStateRe = regexp.MustCompile(`^Player (\S+) hold_state kind=(\S+) tick=(\d+) x=(\S+) y=(\S+) hp=(-?\d+)$`)

// HoldStateLine is one parsed hold_state line.
type HoldStateLine struct {
	// LineNo is the 1-based line number in the log.
	LineNo int       `json:"line"`
	TS     time.Time `json:"ts"`
	UserID string    `json:"user_id"`
	Kind   string    `json:"kind"`
	Tick   uint64    `json:"tick"`
	// Resolved is false when the server could not resolve the entity (x=NaN y=NaN
	// hp=-1): then X, Y and HP carry no state.
	Resolved bool    `json:"resolved"`
	X        float32 `json:"x"`
	Y        float32 `json:"y"`
	HP       int     `json:"hp"`
}

// HoldStateLog is every hold_state line of a game server log, with counts of
// what else the log held.
type HoldStateLog struct {
	Lines      []HoldStateLine
	Reconnects []ReconnectLine
	// Total counts non-empty lines, JSON those that parsed as a JSON object and
	// NonJSON the rest (docker framing, a stack trace, a plain-text logger).
	Total, JSON, NonJSON int
	// Malformed counts JSON lines whose message carries hold_state but does not
	// parse (or whose ts does not); MalformedSamples keeps a few. Any of them
	// fails the verdict: an unparseable line could have been a sample's match.
	Malformed        int
	MalformedSamples []string
}

type ReconnectLine struct {
	LineNo int
	TS     time.Time
	UserID string
}

// ParseHoldStateLog reads a game server log (JSON lines; non-JSON lines are
// counted and skipped) and returns its hold_state lines in log order.
func ParseHoldStateLog(r io.Reader) (*HoldStateLog, error) {
	out := &HoldStateLog{}
	br := bufio.NewReaderSize(r, 64*1024)
	lineNo := 0
	for {
		raw, err := br.ReadString('\n')
		if raw != "" {
			lineNo++
			out.add(lineNo, raw)
		}
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("read log: %w", err)
		}
	}
}

func (l *HoldStateLog) add(lineNo int, raw string) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return
	}
	l.Total++
	if !strings.HasPrefix(line, "{") {
		l.NonJSON++
		return
	}
	var doc struct {
		TS  string `json:"ts"`
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		l.NonJSON++
		return
	}
	l.JSON++
	if strings.HasPrefix(doc.Msg, "Player ") && strings.HasSuffix(doc.Msg, " reconnected, hold cancelled") {
		user := strings.TrimSuffix(strings.TrimPrefix(doc.Msg, "Player "), " reconnected, hold cancelled")
		if at, err := time.Parse(time.RFC3339Nano, doc.TS); err == nil && user != "" {
			l.Reconnects = append(l.Reconnects, ReconnectLine{LineNo: lineNo, TS: at, UserID: user})
		}
	}
	if !strings.Contains(doc.Msg, holdStateMarker) {
		return
	}
	h, err := parseHoldState(doc.TS, doc.Msg)
	if err != nil {
		l.Malformed++
		if len(l.MalformedSamples) < maxMalformedHoldLines {
			l.MalformedSamples = append(l.MalformedSamples, fmt.Sprintf("line %d: %v: %s", lineNo, err, doc.Msg))
		}
		return
	}
	h.LineNo = lineNo
	l.Lines = append(l.Lines, h)
}

// parseHoldState parses one hold_state message and its ts.
func parseHoldState(ts, msg string) (HoldStateLine, error) {
	m := holdStateRe.FindStringSubmatch(msg)
	if m == nil {
		return HoldStateLine{}, errors.New("hold_state message does not match the contract")
	}
	at, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return HoldStateLine{}, fmt.Errorf("ts %q: %w", ts, err)
	}
	h := HoldStateLine{TS: at.UTC(), UserID: m[1], Kind: m[2]}
	if h.Kind != holdKindHold && h.Kind != holdKindRelease {
		return HoldStateLine{}, fmt.Errorf("kind %q is neither hold nor release", h.Kind)
	}
	if h.Tick, err = strconv.ParseUint(m[3], 10, 64); err != nil {
		return HoldStateLine{}, fmt.Errorf("tick: %w", err)
	}
	// float32 rendered with "R" round-trips exactly through a 32-bit parse.
	x, errX := strconv.ParseFloat(m[4], 32)
	y, errY := strconv.ParseFloat(m[5], 32)
	if errX != nil || errY != nil {
		return HoldStateLine{}, fmt.Errorf("position x=%s y=%s does not parse", m[4], m[5])
	}
	if h.HP, err = strconv.Atoi(m[6]); err != nil {
		return HoldStateLine{}, fmt.Errorf("hp: %w", err)
	}
	finite := !math.IsNaN(x) && !math.IsNaN(y) && !math.IsInf(x, 0) && !math.IsInf(y, 0)
	h.Resolved = finite && h.HP >= 0
	if h.Resolved {
		h.X, h.Y = float32(x), float32(y)
	} else {
		h.HP = -1
	}
	return h, nil
}

// OpenHoldStateLog reads the log at path, gunzipping it when it is gzip (by
// content, whatever its name).
func OpenHoldStateLog(path string) (*HoldStateLog, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	defer f.Close()
	br := bufio.NewReader(f)
	magic, _ := br.Peek(2)
	var r io.Reader = br
	if bytes.Equal(magic, []byte{0x1f, 0x8b}) {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("gunzip log: %w", err)
		}
		defer gz.Close()
		r = gz
	}
	return ParseHoldStateLog(r)
}

// LoadChurnResult reads a loadtest result file: one result object, or an array
// of them of which exactly one carries a churn block.
func LoadChurnResult(r io.Reader) (*Result, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read result: %w", err)
	}
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		var all []*Result
		if err := json.Unmarshal(data, &all); err != nil {
			return nil, fmt.Errorf("parse result array: %w", err)
		}
		var found *Result
		for _, res := range all {
			if res != nil && res.Churn != nil {
				if found != nil {
					return nil, errors.New("result array holds more than one churn run; judge one at a time")
				}
				found = res
			}
		}
		if found == nil {
			return nil, errors.New("result array holds no churn run")
		}
		return found, nil
	}
	var res Result
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("parse result: %w", err)
	}
	if res.Churn == nil {
		return nil, errors.New("result has no churn block (not a -churn-interval run)")
	}
	return &res, nil
}

// ChurnJudgement is the churnjudge verdict of one churn run.
type ChurnJudgement struct {
	Schema     string `json:"schema"`
	RunID      string `json:"run_id"`
	Label      string `json:"label,omitempty"`
	Mode       string `json:"mode"`
	ResultFile string `json:"result_file,omitempty"`
	LogFile    string `json:"log_file,omitempty"`
	// PositionEpsilon is the position tolerance, in world units: float32 rounding
	// only. MatchSlackSec is churnJudgeSlack.
	PositionEpsilon float64 `json:"position_epsilon_units"`
	MatchSlackSec   float64 `json:"match_slack_sec"`

	// InProcessPass and InProcessReason are result.json's churn verdict (rejoins,
	// aborts, baselines, received ratio, return to baseline), required to pass.
	InProcessPass   bool   `json:"in_process_pass"`
	InProcessReason string `json:"in_process_reason,omitempty"`
	// LoadtestVerdict is result.json's run verdict (Evaluate): valid, degraded,
	// invalid or missing; LoadtestReason is its reason. An invalid run is not a
	// measurement (validityFailure) and a missing verdict leaves that unproven:
	// either fails the judgement.
	LoadtestVerdict string `json:"loadtest_verdict"`
	LoadtestReason  string `json:"loadtest_reason,omitempty"`
	Drops           int    `json:"drops"`
	SampleCount     int    `json:"samples"`

	Log JudgeLogStats `json:"log"`

	// Evaluated is the samples matched with exactly one resolved hold_state line
	// and judged: Clean + DamagedBeforeHold.
	Evaluated    int `json:"evaluated"`
	Clean        int `json:"clean"`
	CleanPass    int `json:"clean_pass"`
	CleanFail    int `json:"clean_fail"`
	EntityFail   int `json:"entity_fail"`
	PositionFail int `json:"position_fail"`
	HPFail       int `json:"hp_fail"`
	// DamagedBeforeHold counts samples whose hold-start state differs from the
	// bot's at-rest record (or that the bot saw change before dropping), restored
	// or not; never passes.
	DamagedBeforeHold           int    `json:"damaged_before_hold"`
	DamagedRestored             int    `json:"damaged_restored"`
	DamagedNotRestored          int    `json:"damaged_not_restored"`
	ExplainedByPostResumeDamage int    `json:"explained_by_post_resume_damage,omitempty"`
	EventsSchema                string `json:"events_schema,omitempty"`
	DamageDuringHold            int    `json:"damage_during_hold,omitempty"`
	BoundaryEvents              int    `json:"boundary_events,omitempty"`
	EventsObserved              uint64 `json:"events_observed,omitempty"`
	EventsDropped               uint64 `json:"events_dropped,omitempty"`
	CoverageDropped             uint64 `json:"coverage_dropped,omitempty"`
	// Unevaluable counts samples that could not be judged, by reason.
	Unevaluable        int            `json:"unevaluable"`
	UnevaluableReasons map[string]int `json:"unevaluable_reasons,omitempty"`
	// ByKind splits the judged samples by the kind of their hold_state line.
	ByKind map[string]*JudgeKindCounts `json:"by_kind"`
	// GracefulDropsHeld counts graceful-mode samples whose line is kind=hold: the
	// server never saw the MsgDisconnect and held the entity instead (#544).
	// AbruptDropsReleased counts the converse, which should not happen.
	GracefulDropsHeld   int `json:"graceful_drops_held"`
	AbruptDropsReleased int `json:"abrupt_drops_released"`
	// Harness diagnostics cover the whole run, including final teardown; they
	// do not prove that the application processed a transport-ACKed leave.
	GracefulLeaves         int `json:"graceful_leaves"`
	DisconnectSendFailures int `json:"disconnect_send_failures"`
	DisconnectAckTimeouts  int `json:"disconnect_ack_timeouts"`
	DisconnectAckUnknown   int `json:"disconnect_ack_unknown"`
	// MaxPositionDistance is the largest reference-to-rejoin displacement over the
	// judged samples whose entity was present.
	MaxPositionDistance float64 `json:"max_position_distance_units"`
	// LineMinusDropMs is the distribution of (hold_state ts - drop) over the
	// matched samples: the server's detection delay plus the clock offset.
	LineMinusDropMs Dist `json:"line_minus_drop_ms"`

	Judged []JudgeSample `json:"judged"`

	Pass   bool   `json:"pass"`
	Reason string `json:"reason,omitempty"`
}

// JudgeLogStats is what the log held.
type JudgeLogStats struct {
	Lines          int            `json:"lines"`
	JSONLines      int            `json:"json_lines"`
	NonJSONLines   int            `json:"non_json_lines"`
	HoldStateLines int            `json:"hold_state_lines"`
	ByKind         map[string]int `json:"hold_state_by_kind"`
	// RunLinesUnmatched counts hold_state lines of this run's users (a sample's
	// user, or the pre-signed "lt-<run id>-" prefix) that no sample matched, by
	// kind: the end-of-run teardown of every bot, and any drop the harness did not
	// record.
	RunLinesUnmatched map[string]int `json:"run_lines_unmatched_by_kind"`
	Malformed         int            `json:"malformed_hold_state_lines"`
	MalformedSamples  []string       `json:"malformed_samples,omitempty"`
}

// JudgeKindCounts is the judged samples of one hold_state kind.
type JudgeKindCounts struct {
	ExplainedByPostResumeDamage int `json:"explained_by_post_resume_damage,omitempty"`
	Samples                     int `json:"samples"`
	CleanPass                   int `json:"clean_pass"`
	CleanFail                   int `json:"clean_fail"`
	DamagedRestored             int `json:"damaged_restored"`
	DamagedNotRestored          int `json:"damaged_not_restored"`
	Unresolved                  int `json:"unresolved"`
}

// JudgeSample is the judgement of one sample.
type JudgeSample struct {
	ObserverCovered       bool      `json:"observer_covered,omitempty"`
	EstimatedReattachTick *float64  `json:"estimated_reattach_tick,omitempty"`
	ExpectedObservedHP    *int      `json:"expected_observed_hp,omitempty"`
	ObservedDamage        int       `json:"observed_damage,omitempty"`
	ObservedHealing       int       `json:"observed_healing,omitempty"`
	DamageDuringHold      int       `json:"damage_during_hold,omitempty"`
	BoundaryEvents        int       `json:"boundary_events,omitempty"`
	UserID                string    `json:"user_id"`
	Mode                  string    `json:"mode"`
	DropUTC               time.Time `json:"drop_utc"`
	// Class is clean_pass, clean_fail, damaged_restored, damaged_not_restored or
	// unevaluable; Reason the unevaluable reason or the failed fields.
	Class  string `json:"class"`
	Reason string `json:"reason,omitempty"`
	// Candidates is how many hold_state lines matched; Kind, HoldLine and
	// Reference describe the one used.
	Candidates int          `json:"candidates"`
	Kind       string       `json:"kind,omitempty"`
	HoldLine   int          `json:"hold_line,omitempty"`
	Reference  *SampleState `json:"reference,omitempty"`
	Record     SampleState  `json:"record"`
	After      SampleAfter  `json:"after"`
	// DamagedBy lists why a sample is damaged_before_hold: hp, position,
	// self_seen.
	DamagedBy []string `json:"damaged_by,omitempty"`
	// Distance is the reference-to-rejoin displacement, absent when the entity
	// was not in the first keyframe.
	Distance        *float64 `json:"distance_units,omitempty"`
	LineMinusDropMs *float64 `json:"line_minus_drop_ms,omitempty"`

	// The three fields of a judged sample (false on an unevaluable one).
	entityOK, positionOK, hpOK bool
}

// stateDistance is the planar distance between two positions, in world units.
func stateDistance(ax, ay, bx, by float32) float64 {
	return math.Hypot(float64(ax)-float64(bx), float64(ay)-float64(by))
}

// matchHoldLines returns the hold_state lines that belong to sample s.
func matchHoldLines(lines []HoldStateLine, s ChurnSample) []HoldStateLine {
	from := s.DropUTC.Add(-churnJudgeSlack)
	to := s.JoinOKUTC.Add(churnJudgeSlack)
	var out []HoldStateLine
	for _, h := range lines {
		if h.UserID != s.UserID || h.TS.Before(from) || h.TS.After(to) {
			continue
		}
		if h.Tick < s.Record.Tick || (s.After.Tick > 0 && h.Tick > s.After.Tick) {
			continue
		}
		out = append(out, h)
	}
	return out
}

// judgeSample judges one sample against the log's hold_state lines.
func judgeSample(s ChurnSample, lines []HoldStateLine) (JudgeSample, *HoldStateLine) {
	js := JudgeSample{UserID: s.UserID, Mode: s.Mode, DropUTC: s.DropUTC, Record: s.Record, After: s.After}
	unevaluable := func(reason string) (JudgeSample, *HoldStateLine) {
		js.Class, js.Reason = judgeUnevaluable, reason
		return js, nil
	}
	if s.QuiesceTimeout {
		// No acknowledged rest, so no record to classify against.
		return unevaluable(unevalQuiesceTimeout)
	}
	if s.DropUTC.IsZero() || s.JoinOKUTC.IsZero() {
		return unevaluable(unevalNoTimestamps)
	}
	cands := matchHoldLines(lines, s)
	js.Candidates = len(cands)
	switch len(cands) {
	case 0:
		return unevaluable(unevalNoHoldLine)
	case 1:
	default:
		return unevaluable(unevalAmbiguous)
	}
	h := cands[0]
	js.Kind, js.HoldLine = h.Kind, h.LineNo
	off := round2(float64(h.TS.Sub(s.DropUTC)) / float64(time.Millisecond))
	js.LineMinusDropMs = &off
	if !h.Resolved {
		js.Class, js.Reason = judgeUnevaluable, unevalUnresolvedLine
		return js, &h
	}
	ref := SampleState{Tick: h.Tick, X: h.X, Y: h.Y, HP: h.HP}
	js.Reference = &ref

	if ref.HP != s.Record.HP {
		js.DamagedBy = append(js.DamagedBy, "hp")
	}
	if stateDistance(ref.X, ref.Y, s.Record.X, s.Record.Y) > positionEpsilon {
		js.DamagedBy = append(js.DamagedBy, "position")
	}
	if s.SelfDamaged {
		js.DamagedBy = append(js.DamagedBy, "self_seen")
	}
	damaged := len(js.DamagedBy) > 0

	entityOK := s.After.OK && s.After.ID == s.EntityID
	positionOK, hpOK := false, false
	if s.After.OK {
		d := round6(stateDistance(s.After.X, s.After.Y, ref.X, ref.Y))
		js.Distance = &d
		positionOK = entityOK && stateDistance(s.After.X, s.After.Y, ref.X, ref.Y) <= positionEpsilon
		hpOK = entityOK && s.After.HP == ref.HP
	}
	js.entityOK, js.positionOK, js.hpOK = entityOK, positionOK, hpOK
	pass := entityOK && positionOK && hpOK
	if !pass {
		var bad []string
		if !s.After.OK {
			bad = append(bad, "entity absent from the first keyframe")
		} else {
			if !entityOK {
				bad = append(bad, "entity")
			}
			if !positionOK {
				bad = append(bad, "position")
			}
			if !hpOK {
				bad = append(bad, "hp")
			}
		}
		js.Reason = strings.Join(bad, ", ")
	}
	switch {
	case !damaged && pass:
		js.Class = judgeCleanPass
	case !damaged:
		js.Class = judgeCleanFail
	case pass:
		js.Class = judgeDamagedRestored
	default:
		js.Class = judgeDamagedNotRestored
	}
	return js, &h
}

// JudgeChurn judges every sample of a churn result against the server's
// hold_state lines and returns the G5 continuity verdict.
func JudgeChurn(res *Result, log *HoldStateLog, baseHzOverride ...float64) (*ChurnJudgement, error) {
	if res == nil || res.Churn == nil {
		return nil, errors.New("result has no churn block")
	}
	if log == nil {
		return nil, errors.New("no log")
	}
	c := res.Churn
	baseHz := res.Config.SimCriticalHz
	if baseHz <= 0 {
		baseHz = 60
	}
	if len(baseHzOverride) > 0 {
		baseHz = baseHzOverride[0]
	}
	if math.IsNaN(baseHz) || math.IsInf(baseHz, 0) || baseHz <= 0 {
		return nil, errors.New("base Hz must be finite and positive")
	}
	worldEvery := 4.0
	if res.Config.SimCriticalHz > 0 && res.Config.SimWorldHz > 0 {
		ratio := res.Config.SimCriticalHz / res.Config.SimWorldHz
		if ratio >= 1 && !math.IsInf(ratio, 0) {
			// Round up a non-integral cadence to keep the boundary conservative.
			worldEvery = math.Ceil(ratio)
		}
	}
	j := &ChurnJudgement{
		Schema: ChurnJudgeSchema, RunID: res.RunID, Label: res.Label, Mode: c.Mode,
		PositionEpsilon: positionEpsilon, MatchSlackSec: churnJudgeSlack.Seconds(),
		InProcessPass: c.Pass, InProcessReason: c.Reason,
		LoadtestVerdict: loadtestVerdict(res.Verdict), LoadtestReason: res.Verdict.Reason,
		Drops: c.Drops, SampleCount: len(c.Samples),
		GracefulLeaves:         res.Client.GracefulLeaves,
		DisconnectSendFailures: res.Client.DisconnectSendFailures,
		DisconnectAckTimeouts:  res.Client.DisconnectAckTimeouts,
		DisconnectAckUnknown:   res.Client.DisconnectAckUnknown,
		ByKind:                 map[string]*JudgeKindCounts{},
		Log: JudgeLogStats{
			Lines: log.Total, JSONLines: log.JSON, NonJSONLines: log.NonJSON,
			HoldStateLines: len(log.Lines), ByKind: map[string]int{}, RunLinesUnmatched: map[string]int{},
			Malformed: log.Malformed, MalformedSamples: append([]string(nil), log.MalformedSamples...),
		},
	}
	for _, h := range log.Lines {
		j.Log.ByKind[h.Kind]++
	}

	users := map[string]bool{}
	used := map[int]bool{}
	offsets := NewSamples(len(c.Samples))
	for _, s := range c.Samples {
		users[s.UserID] = true
		js, h := judgeSample(s, log.Lines)
		if c.EventsSchema == "rpg-mmo.churn-events/v1" && h != nil && js.Reference != nil {
			explainChurnHP(&js, *h, s, log.Reconnects, c.Events, baseHz, worldEvery, c.ObserverCoverage[s.UserID])
		}
		if h != nil {
			used[h.LineNo] = true
			kc := j.ByKind[h.Kind]
			if kc == nil {
				kc = &JudgeKindCounts{}
				j.ByKind[h.Kind] = kc
			}
			kc.Samples++
			switch js.Class {
			case judgeCleanPass:
				kc.CleanPass++
			case judgeCleanFail:
				kc.CleanFail++
			case judgeDamagedRestored:
				kc.DamagedRestored++
			case judgeDamagedNotRestored:
				kc.DamagedNotRestored++
			case judgeExplainedDamage:
				kc.ExplainedByPostResumeDamage++
			default:
				kc.Unresolved++
			}
			switch {
			case s.Mode == ChurnGraceful && h.Kind == holdKindHold:
				j.GracefulDropsHeld++
			case s.Mode == ChurnAbrupt && h.Kind == holdKindRelease:
				j.AbruptDropsReleased++
			}
			if js.LineMinusDropMs != nil {
				offsets.Add(*js.LineMinusDropMs)
			}
		}
		if js.Distance != nil && *js.Distance > j.MaxPositionDistance {
			j.MaxPositionDistance = *js.Distance
		}
		j.tally(js)
		j.Judged = append(j.Judged, js)
	}
	runPrefix := "lt-" + res.RunID + "-"
	for _, h := range log.Lines {
		if (users[h.UserID] || strings.HasPrefix(h.UserID, runPrefix)) && !used[h.LineNo] {
			j.Log.RunLinesUnmatched[h.Kind]++
		}
	}
	j.LineMinusDropMs = offsets.Describe()
	if c.EventsSchema != "" {
		j.EventsSchema = c.EventsSchema
		j.EventsObserved, j.EventsDropped = c.EventsObserved, c.EventsDropped
		j.CoverageDropped = c.CoverageDropped
	}
	j.MaxPositionDistance = round6(j.MaxPositionDistance)
	j.Pass, j.Reason = j.verdict()
	return j, nil
}

// tally counts one judged sample.
func (j *ChurnJudgement) tally(js JudgeSample) {
	j.DamageDuringHold += js.DamageDuringHold
	j.BoundaryEvents += js.BoundaryEvents
	switch js.Class {
	case judgeExplainedDamage:
		j.ExplainedByPostResumeDamage++
		if len(js.DamagedBy) > 0 {
			j.DamagedBeforeHold++
		}
	case judgeUnevaluable:
		j.Unevaluable++
		if j.UnevaluableReasons == nil {
			j.UnevaluableReasons = map[string]int{}
		}
		j.UnevaluableReasons[js.Reason]++
		return
	case judgeCleanPass:
		j.Clean++
		j.CleanPass++
	case judgeCleanFail:
		j.Clean++
		j.CleanFail++
		if !js.entityOK {
			j.EntityFail++
		}
		if !js.positionOK {
			j.PositionFail++
		}
		if !js.hpOK {
			j.HPFail++
		}
	case judgeDamagedRestored:
		j.DamagedBeforeHold++
		j.DamagedRestored++
	case judgeDamagedNotRestored:
		j.DamagedBeforeHold++
		j.DamagedNotRestored++
	}
	j.Evaluated++
}

// The loadtest run verdicts loadtestVerdict reports.
const (
	loadtestVerdictValid    = "valid"
	loadtestVerdictDegraded = "degraded"
	loadtestVerdictInvalid  = "invalid"
	loadtestVerdictMissing  = "missing"
)

// loadtestVerdict classifies a result's recorded run verdict. Evaluate never
// returns the zero Verdict (a level that passes has all four criteria true, one
// that fails has a Reason), so the zero value means the result carries none.
func loadtestVerdict(v Verdict) string {
	switch {
	case v == (Verdict{}):
		return loadtestVerdictMissing
	case v.Invalid:
		return loadtestVerdictInvalid
	case v.Degraded:
		return loadtestVerdictDegraded
	}
	return loadtestVerdictValid
}

// verdict applies the pass rule. The reason lists every failing condition.
func (j *ChurnJudgement) verdict() (bool, string) {
	var why []string
	if j.DamageDuringHold > 0 {
		why = append(why, fmt.Sprintf("%d damage event(s) during hold", j.DamageDuringHold))
	}
	if j.EventsDropped > 0 {
		why = append(why, fmt.Sprintf("%d event observation(s) dropped at recorder cap", j.EventsDropped))
	}
	if j.CoverageDropped > 0 {
		why = append(why, fmt.Sprintf("%d coverage observation(s) dropped at recorder cap", j.CoverageDropped))
	}
	switch j.LoadtestVerdict {
	case loadtestVerdictInvalid:
		r := j.LoadtestReason
		if r == "" {
			r = "INVALID (no reason recorded)"
		}
		why = append(why, "loadtest verdict "+r)
	case loadtestVerdictMissing:
		why = append(why, "result carries no loadtest verdict, so its validity is unproven")
	}
	if !j.InProcessPass {
		why = append(why, "in-process churn verdict failed: "+j.InProcessReason)
	}
	if j.Log.Malformed > 0 {
		why = append(why, fmt.Sprintf("%d hold_state line(s) in the log do not parse", j.Log.Malformed))
	}
	if j.SampleCount != j.Drops {
		why = append(why, fmt.Sprintf("%d sample(s) for %d drop(s)", j.SampleCount, j.Drops))
	}
	if j.Unevaluable > 0 {
		why = append(why, fmt.Sprintf("%d sample(s) unevaluable (%s)", j.Unevaluable, failureSummary(j.UnevaluableReasons)))
	}
	if j.CleanFail > 0 {
		why = append(why, fmt.Sprintf("continuity %d/%d clean samples (entity fail %d, position fail %d, hp fail %d)",
			j.CleanPass, j.Clean, j.EntityFail, j.PositionFail, j.HPFail))
	}
	if j.DamagedNotRestored > 0 {
		why = append(why, fmt.Sprintf("%d/%d damaged_before_hold sample(s) not restored to the hold-start state",
			j.DamagedNotRestored, j.DamagedBeforeHold))
	}
	if j.Clean == 0 {
		why = append(why, fmt.Sprintf("no clean continuity sample (damaged_before_hold %d: restored %d, not restored %d)",
			j.DamagedBeforeHold, j.DamagedRestored, j.DamagedNotRestored))
	}
	if len(why) > 0 {
		return false, strings.Join(why, "; ")
	}
	return true, ""
}

// WriteChurnJudgement prints the human summary of a judgement.
func WriteChurnJudgement(w io.Writer, j *ChurnJudgement) {
	fmt.Fprintf(w, "--- churnjudge (run %s, mode=%s) ---\n", j.RunID, j.Mode)
	if j.EventsSchema != "" {
		fmt.Fprintf(w, "  server events observed %d (before dedup), dropped %d; explained hp changes %d (neither pass nor failure); damage_during_hold %d; boundary_events %d\n", j.EventsObserved, j.EventsDropped, j.ExplainedByPostResumeDamage, j.DamageDuringHold, j.BoundaryEvents)
	}
	fmt.Fprintf(w, "  log: %d lines (%d JSON, %d non-JSON), hold_state %d (%s), malformed %d\n",
		j.Log.Lines, j.Log.JSONLines, j.Log.NonJSONLines, j.Log.HoldStateLines, kindSummary(j.Log.ByKind), j.Log.Malformed)
	fmt.Fprintf(w, "  samples %d for %d drops   evaluated %d   clean pass %d/%d (entity fail %d, position fail %d, hp fail %d)   damaged_before_hold %d (restored %d / explained %d / not restored %d)   unevaluable %d",
		j.SampleCount, j.Drops, j.Evaluated, j.CleanPass, j.Clean, j.EntityFail, j.PositionFail, j.HPFail,
		j.DamagedBeforeHold, j.DamagedRestored, j.ExplainedByPostResumeDamage, j.DamagedNotRestored, j.Unevaluable)
	if j.Unevaluable > 0 {
		fmt.Fprintf(w, " (%s)", failureSummary(j.UnevaluableReasons))
	}
	fmt.Fprintln(w)
	kinds := make([]string, 0, len(j.ByKind))
	for k := range j.ByKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		kc := j.ByKind[k]
		fmt.Fprintf(w, "  kind=%s: samples %d   clean pass %d / fail %d   damaged restored %d / not restored %d   unresolved %d\n",
			k, kc.Samples, kc.CleanPass, kc.CleanFail, kc.DamagedRestored, kc.DamagedNotRestored, kc.Unresolved)
	}
	fmt.Fprintf(w, "  graceful drops held (MsgDisconnect not seen, #544) %d   abrupt drops released %d   unmatched hold_state lines of this run: %s\n",
		j.GracefulDropsHeld, j.AbruptDropsReleased, kindSummary(j.Log.RunLinesUnmatched))
	fmt.Fprintf(w, "  graceful leaves (whole run, including teardown) %d   send failures %d   ACK timeouts %d   ACK unknown %d\n",
		j.GracefulLeaves, j.DisconnectSendFailures, j.DisconnectAckTimeouts, j.DisconnectAckUnknown)
	fmt.Fprintf(w, "  max position distance %.6f units (epsilon %.2f)   hold_state ts - drop (ms, p50/p99/max) %.1f/%.1f/%.1f\n",
		j.MaxPositionDistance, j.PositionEpsilon, j.LineMinusDropMs.P50, j.LineMinusDropMs.P99, j.LineMinusDropMs.Max)
	inproc := "PASS"
	if !j.InProcessPass {
		inproc = "FAIL (" + j.InProcessReason + ")"
	}
	fmt.Fprintf(w, "  in-process churn verdict: %s\n", inproc)
	lt := j.LoadtestVerdict
	if j.LoadtestReason != "" {
		lt += " (" + j.LoadtestReason + ")"
	}
	fmt.Fprintf(w, "  loadtest verdict: %s\n", lt)
	shown := 0
	for _, js := range j.Judged {
		if js.Class == judgeCleanPass || js.Class == judgeDamagedRestored || shown >= 10 {
			continue
		}
		shown++
		fmt.Fprintf(w, "  %s: %s %s record %s reference %s after %s\n",
			js.Class, js.UserID, js.Reason, stateText(js.Record), refText(js.Reference), afterText(js.After))
	}
	for _, m := range j.Log.MalformedSamples {
		fmt.Fprintf(w, "  malformed: %s\n", m)
	}
	if j.Pass {
		fmt.Fprintln(w, "  CHURNJUDGE PASS")
	} else {
		fmt.Fprintf(w, "  CHURNJUDGE FAIL: %s\n", j.Reason)
	}
}

func kindSummary(m map[string]int) string {
	if len(m) == 0 {
		return "none"
	}
	return failureSummary(m)
}

func stateText(s SampleState) string {
	return fmt.Sprintf("hp %d at (%g, %g) tick %d", s.HP, s.X, s.Y, s.Tick)
}

func refText(s *SampleState) string {
	if s == nil {
		return "none"
	}
	return stateText(*s)
}

func afterText(a SampleAfter) string {
	if !a.OK {
		return fmt.Sprintf("absent (keyframe tick %d)", a.Tick)
	}
	return fmt.Sprintf("%s hp %d at (%g, %g) tick %d", a.ID, a.HP, a.X, a.Y, a.Tick)
}
