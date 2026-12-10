// Command faultprobe sends malformed input to a running stack and reports, per
// case, what the server did with it: closed the connection, replied with an
// error, ignored it, or kept a session alive that it should have dropped. After
// every case it checks that the server is still healthy with an independent,
// fresh, legitimate connection, and it can diff the server's own counters
// (/metrics, /status) across the case.
//
// It is the malformed-input leg of the readiness gate G5 fault matrix (ClickUp
// I4). It is NOT a load or DoS tool: every connection it opens goes through a
// self-imposed pacer (gateway connections per minute, KCP sessions per minute,
// one datagram per -datagram-interval), it only ever dials the two addresses it
// is given, and the largest single thing it sends is one oversized frame.
//
// Typical run against a local compose stack (secrets come from the environment
// and are never printed):
//
//	export JWT_SECRET=... JOIN_TOKEN_SECRET=... TRANSPORT_KEY=...
//	faultprobe -gateway-addr 127.0.0.1:8000 -gameserver-addr 127.0.0.1:9200 \
//	    -server-id gs-dotnet-map_01 -join direct \
//	    -gameserver-metrics http://127.0.0.1:9101/metrics \
//	    -json results/faultprobe.json
//
// Against a TLS gateway and a GAMESERVER_SEALED=require game server add
// -gateway-tls (with -gateway-ca <pem> or -gateway-tls-insecure) and -sealed.
//
// `faultprobe -list` prints every case with what a clean reject means for it.
//
// Exit codes: 0 when every selected case ran (whatever its verdict), 1 when the
// probe could not run (bad flags, the baseline health check failed), 3 with
// -strict when at least one case was FAIL or ERROR.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := realMain(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// realMain is main without the process globals, so tests can drive it.
func realMain(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cfg, err := parseConfig(getenv, args)
	if err != nil {
		fmt.Fprintf(stderr, "faultprobe: %v\n", err)
		return 1
	}
	if cfg.List {
		writeCaseList(stdout, allCases())
		return 0
	}

	p, err := newProber(cfg, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "faultprobe: %v\n", err)
		return 1
	}
	rep, err := p.Run(ctx)
	if rep != nil {
		writeTable(stdout, rep)
		if cfg.JSONOut != "" {
			if werr := writeJSONFile(cfg.JSONOut, stdout, rep); werr != nil {
				fmt.Fprintf(stderr, "faultprobe: %v\n", werr)
				return 1
			}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "faultprobe: %v\n", err)
		return 1
	}
	if cfg.Strict && (rep.Summary.Fail > 0 || rep.Summary.Error > 0) {
		return 3
	}
	return 0
}
