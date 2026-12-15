// persistcheck compares final hold/release observations with a psql CSV dump.
package main

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/duycuong/rpg-mmo/loadtest/load"
)

type state struct {
	UserID string    `json:"user_id"`
	X      float32   `json:"x"`
	Y      float32   `json:"y"`
	HP     int       `json:"hp"`
	At     time.Time `json:"at"`
}
type comparison struct {
	UserID string               `json:"user_id"`
	Class  string               `json:"class"`
	Hold   state                `json:"hold"`
	Row    *state               `json:"row,omitempty"`
	Bot    *load.TeardownPlayer `json:"bot,omitempty"`
}
type counts struct {
	FailedSave         int `json:"failed_save"`
	SQL53300           int `json:"sql_53300"`
	TooManyConnections int `json:"too_many_connections"`
	SaveRetries        int `json:"save_retries"`
	SaveFinalFailures  int `json:"save_final_failures"`
}
type report struct {
	Since   time.Time      `json:"since"`
	Until   time.Time      `json:"until"`
	Pass    bool           `json:"pass"`
	Counts  map[string]int `json:"classes"`
	Logs    counts         `json:"log_lines"`
	Players []comparison   `json:"players"`
}

var holdRE = regexp.MustCompile(`Player (\S+) hold_state kind=(hold|release) tick=(\d+) x=(\S+) y=(\S+) hp=(-?\d+)`)

// Exact rendered AsyncSaver.cs templates from #565. FailedSave includes both.
var retryRE = regexp.MustCompile(`Failed to save player \S+ on removal \(attempt \d+/\d+\); retrying`)
var finalRE = regexp.MustCompile(`Failed to save player \S+ on removal after \d+ attempts; giving up`)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("persistcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	logPath := fs.String("log", "", "server JSONL or timestamped plain log (required)")
	rowsPath := fs.String("states", "", "player_states CSV with header (required)")
	resultPath := fs.String("result", "", "optional loadtest result.json; requires evidence for every teardown bot")
	sinceFlag := fs.String("since", "", "inclusive RFC3339Nano start (required)")
	untilFlag := fs.String("until", "", "inclusive RFC3339Nano end (required)")
	outPath := fs.String("out", "persistcheck.json", "JSON output path")
	fail := func(err error) int { fmt.Fprintln(stderr, "persistcheck:", err); return 1 }
	if err := fs.Parse(args); err != nil {
		return 1
	}
	since, err := time.Parse(time.RFC3339Nano, *sinceFlag)
	if err != nil {
		return fail(fmt.Errorf("-since: %w", err))
	}
	until, err := time.Parse(time.RFC3339Nano, *untilFlag)
	if err != nil {
		return fail(fmt.Errorf("-until: %w", err))
	}
	if until.Before(since) {
		return fail(fmt.Errorf("-until precedes -since"))
	}
	f, err := os.Open(*logPath)
	if err != nil {
		return fail(err)
	}
	holds, logs, err := readLog(f, since, until)
	f.Close()
	if err != nil {
		return fail(err)
	}
	f, err = os.Open(*rowsPath)
	if err != nil {
		return fail(err)
	}
	rows, err := readRows(f)
	f.Close()
	if err != nil {
		return fail(err)
	}
	bots := map[string]load.TeardownPlayer{}
	if *resultPath != "" {
		data, err := os.ReadFile(*resultPath)
		if err != nil {
			return fail(err)
		}
		var result load.Result
		if err := json.Unmarshal(data, &result); err != nil {
			return fail(err)
		}
		if result.Teardown == nil || len(result.Teardown.Players) == 0 {
			return fail(fmt.Errorf("result has no teardown evidence; supply -teardown explicitly"))
		}
		for _, bot := range result.Teardown.Players {
			if bot.UserID == "" {
				return fail(fmt.Errorf("teardown bot has no user id"))
			}
			h, ok := holds[bot.UserID]
			if !ok || h.At.Before(since) || h.At.After(until) {
				return fail(fmt.Errorf("no final hold_state in window for teardown bot %s", bot.UserID))
			}
			bots[bot.UserID] = bot
		}
	}
	j := judge(holds, rows, since, until, logs)
	for i := range j.Players {
		if bot, ok := bots[j.Players[i].UserID]; ok {
			j.Players[i].Bot = &bot
		}
	}
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(*outPath, append(data, '\n'), 0644); err != nil {
		return fail(err)
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "USER\tCLASS\tHOLD UTC\tROW UPDATED UTC")
	for _, p := range j.Players {
		updated := "-"
		if p.Row != nil {
			updated = p.Row.At.Format(time.RFC3339Nano)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.UserID, p.Class, p.Hold.At.Format(time.RFC3339Nano), updated)
	}
	w.Flush()
	fmt.Fprintf(stdout, "pass=%v players=%d failed_save=%d 53300=%d too_many_connections=%d retries=%d final_failures=%d JSON=%s\n", j.Pass, len(j.Players), logs.FailedSave, logs.SQL53300, logs.TooManyConnections, logs.SaveRetries, logs.SaveFinalFailures, *outPath)
	if !j.Pass {
		return 3
	}
	return 0
}

// logEntry accepts the production {ts,msg}, Docker {time,log} wrapping either
// JSON or plain text, and `RFC3339Nano message` from docker logs --timestamps.
func logEntry(raw string) (time.Time, string) {
	msg := strings.TrimSpace(raw)
	var at time.Time
	exceptionText := ""
	for depth := 0; depth < 4; depth++ {
		var doc struct {
			TS        string `json:"ts"`
			Time      string `json:"time"`
			Msg       string `json:"msg"`
			Exception string `json:"exception"`
			Log       string `json:"log"`
		}
		if strings.HasPrefix(msg, "{") && json.Unmarshal([]byte(msg), &doc) == nil {
			stamp := doc.TS
			if stamp == "" {
				stamp = doc.Time
			}
			if parsed, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				at = parsed.UTC()
			}
			if doc.Exception != "" {
				exceptionText = joinLogText(exceptionText, doc.Exception)
			}
			if doc.Log != "" {
				msg = strings.TrimSpace(doc.Log)
				continue
			}
			if doc.Msg != "" || doc.Exception != "" {
				return at, joinLogText(doc.Msg, exceptionText)
			}
		}
		parts := strings.SplitN(msg, " ", 2)
		if len(parts) == 2 {
			if parsed, err := time.Parse(time.RFC3339Nano, parts[0]); err == nil {
				at = parsed.UTC()
				msg = strings.TrimSpace(parts[1])
				continue
			}
		}
		break
	}
	return at, msg
}

func joinLogText(msg, exception string) string {
	msg = strings.TrimSpace(msg)
	exception = strings.TrimSpace(exception)
	if msg == "" {
		return exception
	}
	if exception == "" {
		return msg
	}
	return msg + "\n" + exception
}

func readLog(r io.Reader, since, until time.Time) (map[string]state, counts, error) {
	last := map[string]state{}
	var out counts
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var previous time.Time
	for scanner.Scan() {
		at, msg := logEntry(scanner.Text())
		relevant := strings.Contains(msg, "hold_state") || strings.Contains(msg, "Failed to save player") || strings.Contains(msg, "53300") || strings.Contains(strings.ToLower(msg), "too many connections")
		// Plain multiline exception continuations inherit the preceding entry's
		// timestamp, so SQLSTATE details on a separate line are counted too.
		if at.IsZero() {
			at = previous
		} else {
			previous = at
		}
		if relevant && at.IsZero() {
			return nil, out, fmt.Errorf("relevant log line has no timestamp: %s", msg)
		}
		inside := !at.Before(since) && !at.After(until)
		if inside {
			if strings.Contains(msg, "Failed to save player") {
				out.FailedSave++
			}
			if strings.Contains(msg, "53300") {
				out.SQL53300++
			}
			if strings.Contains(strings.ToLower(msg), "too many connections") {
				out.TooManyConnections++
			}
			if retryRE.MatchString(msg) {
				out.SaveRetries++
			}
			if finalRE.MatchString(msg) {
				out.SaveFinalFailures++
			}
		}
		if !strings.Contains(msg, "hold_state") {
			continue
		}
		m := holdRE.FindStringSubmatch(msg)
		if m == nil {
			return nil, out, fmt.Errorf("malformed hold_state: %s", msg)
		}
		h, err := parseState(m[1], m[4], m[5], m[6], at)
		if err != nil {
			return nil, out, err
		}
		// Select the last observation over the entire log BEFORE window filtering.
		if old, ok := last[h.UserID]; !ok || !h.At.Before(old.At) {
			last[h.UserID] = h
		}
	}
	return last, out, scanner.Err()
}

func parseState(id, x, y, hp string, at time.Time) (state, error) {
	xv, xe := strconv.ParseFloat(x, 32)
	yv, ye := strconv.ParseFloat(y, 32)
	hv, he := strconv.Atoi(hp)
	if xe != nil || ye != nil || he != nil || math.IsNaN(xv) || math.IsNaN(yv) || math.IsInf(xv, 0) || math.IsInf(yv, 0) {
		return state{}, fmt.Errorf("invalid state for %s: x=%s y=%s hp=%s", id, x, y, hp)
	}
	return state{UserID: id, X: float32(xv), Y: float32(yv), HP: hv, At: at.UTC()}, nil
}

func parseDBTime(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999-07", "2006-01-02 15:04:05.999999999-0700"} {
		if at, err := time.Parse(layout, s); err == nil {
			return at.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid updated_at %q", s)
}

func readRows(r io.Reader) (map[string]state, error) {
	reader := csv.NewReader(r)
	header, err := reader.Read()
	if err != nil {
		return nil, err
	}
	columns := map[string]int{}
	for i, name := range header {
		columns[name] = i
	}
	for _, name := range []string{"user_id", "map_id", "x", "y", "hp", "max_hp", "updated_at"} {
		if _, ok := columns[name]; !ok {
			return nil, fmt.Errorf("CSV missing column %s", name)
		}
	}
	rows := map[string]state{}
	for {
		record, err := reader.Read()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		get := func(name string) string { return record[columns[name]] }
		at, err := parseDBTime(get("updated_at"))
		if err != nil {
			return nil, err
		}
		row, err := parseState(get("user_id"), get("x"), get("y"), get("hp"), at)
		if err != nil {
			return nil, err
		}
		if _, ok := rows[row.UserID]; ok {
			return nil, fmt.Errorf("duplicate CSV user_id %s", row.UserID)
		}
		rows[row.UserID] = row
	}
}

func judge(holds, rows map[string]state, since, until time.Time, logs counts) report {
	out := report{Since: since.UTC(), Until: until.UTC(), Pass: true, Logs: logs, Counts: map[string]int{"match": 0, "mismatch": 0, "missing_row": 0, "stale_row": 0}, Players: []comparison{}}
	for id, h := range holds {
		if h.At.Before(since) || h.At.After(until) {
			continue
		}
		p := comparison{UserID: id, Hold: h, Class: "match"}
		if row, ok := rows[id]; !ok {
			p.Class = "missing_row"
		} else {
			p.Row = &row
			if row.At.Before(h.At.Add(-time.Second)) {
				p.Class = "stale_row"
			} else if row.X != h.X || row.Y != h.Y || row.HP != h.HP {
				p.Class = "mismatch"
			}
		}
		out.Counts[p.Class]++
		if p.Class != "match" {
			out.Pass = false
		}
		out.Players = append(out.Players, p)
	}
	sort.Slice(out.Players, func(i, j int) bool { return out.Players[i].UserID < out.Players[j].UserID })
	if len(out.Players) == 0 || logs.FailedSave > 0 || logs.SQL53300 > 0 || logs.TooManyConnections > 0 {
		out.Pass = false
	}
	return out
}
