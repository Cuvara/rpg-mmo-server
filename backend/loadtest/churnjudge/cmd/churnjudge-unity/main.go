// Command churnjudge-unity gives the G5 continuity verdict of one Unity cell.
//
// The rendered Unity client records no loadtest result.json: its TestLab runner
// writes an events.jsonl per player process. This command reads those files (one
// per process; a U2 relaunch gives a second file for the same user), builds one
// churn sample per injected drop (pre_drop_state ... rejoin_state), and judges them
// against the game server's hold_state lines with the same code as the Go bots
// (load.JudgeChurn: line match, exact entity, position within 0.01 units, exact
// hp), then maps the result onto the classes and the verdict of the pre-registration
// (backend/docs/measurements/2026-12-21-g5-unity-churn-prereg.md, 6.2 and 8.2).
//
//	churnjudge-unity -cell u1 -log gs-log.jsonl -events p1/events.jsonl -events p2/events.jsonl \
//	    [-damage-events damage.json] [-out churnjudge-unity.json]
//
// Cells: u1, u3 and cal are abrupt cuts (the server line must be kind=hold), u2 is a
// graceful leave and relaunch (kind=release), u0 is the control with no drop. cal is
// calibration: counts are produced, the verdict is NOT_COUNTED.
//
// -damage-events is the rule-H event source, a JSON file
//
//	{"schema":"rpg-mmo.churn-events/v1","events":[...load.ChurnEvent...],
//	 "observer_coverage":{"<user>":[{"start":N,"end":N}]}}
//
// Without it, a sample whose entity and position are restored but whose hp differs
// from the hold line is unevaluable (no_damage_event_source), never a pass.
//
// The log and the events files may be gzip. The verdict JSON goes to -out (default:
// churnjudge-unity.json next to the first events file) and the human summary to
// stdout.
//
// Exit codes: 0 PASS or NOT_COUNTED, 3 FAIL, INVALID or INCONCLUSIVE, 1 when it could not
// judge (bad flags, unreadable input).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/duycuong/rpg-mmo/loadtest/churnjudge"
	"github.com/duycuong/rpg-mmo/loadtest/load"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// listFlag is a repeatable string flag.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

// run is main without the process globals, so a test can drive it.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("churnjudge-unity", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var events listFlag
	fs.Var(&events, "events", "Unity TestLab events.jsonl of one player process, plain or gzip (repeatable, at least one)")
	cell := fs.String("cell", "", "cell: u0, u1, u2, u3 or cal (required)")
	runID := fs.String("run-id", "", "run id recorded in the verdict (default: the cell)")
	logPath := fs.String("log", "", "game server log, JSON lines, plain or gzip (required)")
	outPath := fs.String("out", "", "verdict JSON (default: churnjudge-unity.json next to the first -events file)")
	damagePath := fs.String("damage-events", "", "rule-H event source (JSON, schema "+churnjudge.DamageEventsSchema+"); absent: no event source")
	baseHz := fs.Float64("base-hz", churnjudge.DefaultBaseHz, "server base tick rate")
	minClean := fs.Int("min-clean", churnjudge.DefaultMinClean, "floor of clean_pass samples (u1, u2, u3)")
	maxShare := fs.Float64("max-unevaluable-share", churnjudge.DefaultMaxUnevaluableShare, "largest share of attempted drops that may be unevaluable")
	preDrop := fs.Float64("pre-drop-tolerance", churnjudge.DefaultPreDropTolerance, "pre-drop tolerance of a clean sample, world units (does not relax the 0.01 restoration check)")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *cell == "" || *logPath == "" || len(events) == 0 {
		fmt.Fprintln(stderr, "churnjudge-unity: -cell, -log and at least one -events are required")
		fs.Usage()
		return 1
	}
	if _, ok := churnjudge.SpecFor(*cell); !ok {
		fmt.Fprintf(stderr, "churnjudge-unity: unknown cell %q (want u0, u1, u2, u3 or cal)\n", *cell)
		return 1
	}
	if math.IsNaN(*baseHz) || math.IsInf(*baseHz, 0) || *baseHz <= 0 {
		fmt.Fprintln(stderr, "churnjudge-unity: -base-hz must be finite and positive")
		return 1
	}
	if *outPath == "" {
		*outPath = filepath.Join(filepath.Dir(events[0]), "churnjudge-unity.json")
	}

	files := make([]*churnjudge.EventFile, 0, len(events))
	for _, p := range events {
		f, err := churnjudge.OpenEvents(p)
		if err != nil {
			fmt.Fprintf(stderr, "churnjudge-unity: %v\n", err)
			return 1
		}
		files = append(files, f)
	}
	log, err := load.OpenHoldStateLog(*logPath)
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge-unity: %s: %v\n", *logPath, err)
		return 1
	}

	opt := churnjudge.DefaultOptions(*cell)
	opt.RunID, opt.BaseHz, opt.MinClean = *runID, *baseHz, *minClean
	opt.MaxUnevaluableShare, opt.PreDropTolerance = *maxShare, *preDrop
	if *damagePath != "" {
		f, err := os.Open(*damagePath)
		if err != nil {
			fmt.Fprintf(stderr, "churnjudge-unity: %v\n", err)
			return 1
		}
		opt.Damage, err = churnjudge.LoadDamageEvents(f)
		f.Close()
		if err != nil {
			fmt.Fprintf(stderr, "churnjudge-unity: %s: %v\n", *damagePath, err)
			return 1
		}
	}

	j, err := churnjudge.Judge(files, log, opt)
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge-unity: %v\n", err)
		return 1
	}
	j.Log.File, j.DamageFile = *logPath, *damagePath

	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge-unity: encode verdict: %v\n", err)
		return 1
	}
	if err := os.WriteFile(*outPath, append(data, '\n'), 0o644); err != nil {
		fmt.Fprintf(stderr, "churnjudge-unity: %v\n", err)
		return 1
	}
	churnjudge.WriteSummary(stdout, j)
	fmt.Fprintf(stdout, "  verdict written to %s\n", *outPath)
	return j.ExitCode()
}
