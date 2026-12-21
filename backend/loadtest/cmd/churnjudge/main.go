// Command churnjudge gives the G5 continuity verdict of a loadtest churn run.
//
// A churn run (loadtest -churn-interval ...) records one sample per drop in its
// result.json (churn.samples): the bot's at-rest record, the drop, rejoin attempt
// and join OK times, and the first keyframe after the rejoin. The game server
// logs the state it held each dropped entity in, at the moment it marked it
// Linkdead:
//
//	Player {UserId} hold_state kind={hold|release} tick={Tick} x={X} y={Y} hp={Hp}
//
// churnjudge matches every sample with that line in the server log and compares
// the rejoin with it exactly (same entity, position within float32 rounding, same
// hp), counting damaged_before_hold samples on their own. See load/churnjudge.go
// for the rules.
//
//	churnjudge -result result.json -log gs-log.jsonl [-out churnjudge.json]
//
// The log is the game server's JSON-lines console output (docker logs), plain or
// gzip; non-JSON lines are counted and skipped. The verdict JSON goes to -out
// (default: churnjudge.json next to the result) and the human summary to stdout.
//
// Exit codes: 0 PASS, 3 FAIL, 1 when it could not judge (bad flags, unreadable
// or non-churn result, unreadable log).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/duycuong/rpg-mmo/loadtest/load"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main without the process globals, so a test can drive it.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("churnjudge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	resultPath := fs.String("result", "", "loadtest result.json of a churn run (required)")
	logPath := fs.String("log", "", "game server log, JSON lines, plain or gzip (required)")
	outPath := fs.String("out", "", "verdict JSON (default: churnjudge.json next to -result)")
	baseHz := fs.Float64("base-hz", 60, "server base tick rate (default: result config.sim_critical_hz, otherwise 60)")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *resultPath == "" || *logPath == "" {
		fmt.Fprintln(stderr, "churnjudge: -result and -log are required")
		fs.Usage()
		return 1
	}
	if *outPath == "" {
		*outPath = filepath.Join(filepath.Dir(*resultPath), "churnjudge.json")
	}

	f, err := os.Open(*resultPath)
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge: %v\n", err)
		return 1
	}
	res, err := load.LoadChurnResult(f)
	f.Close()
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge: %s: %v\n", *resultPath, err)
		return 1
	}
	log, err := load.OpenHoldStateLog(*logPath)
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge: %s: %v\n", *logPath, err)
		return 1
	}
	var override []float64
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "base-hz" {
			override = []float64{*baseHz}
		}
	})
	j, err := load.JudgeChurn(res, log, override...)
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge: %v\n", err)
		return 1
	}
	j.ResultFile, j.LogFile = *resultPath, *logPath

	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "churnjudge: encode verdict: %v\n", err)
		return 1
	}
	if err := os.WriteFile(*outPath, append(data, '\n'), 0o644); err != nil {
		fmt.Fprintf(stderr, "churnjudge: %v\n", err)
		return 1
	}
	load.WriteChurnJudgement(stdout, j)
	fmt.Fprintf(stdout, "  verdict written to %s\n", *outPath)
	if !j.Pass {
		return 3
	}
	return 0
}
