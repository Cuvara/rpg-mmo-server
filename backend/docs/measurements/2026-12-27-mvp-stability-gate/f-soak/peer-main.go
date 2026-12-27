// Leg-f adapter around a private, patched copy of backend/loadtest/load (see
// build-peers.py and peer-patch.diff). Nakama TLS and gateway TLS both trust
// only the supplied certificate; verification is never disabled.
package main

import (
	"bufio"
	"context"
	"crypto/x509"
	"fmt"
	"os"

	"github.com/duycuong/rpg-mmo/loadtest/load"
)

func main() {
	if os.Getenv("SOAK_GO") != "1" {
		fmt.Fprintln(os.Stderr, "explicit GO required")
		os.Exit(1)
	}
	pem, err := os.ReadFile(os.Getenv("SOAK_CA_FILE"))
	if err != nil {
		fail("certificate file unavailable")
	}
	if !x509.NewCertPool().AppendCertsFromPEM(pem) {
		fail("certificate parse failed")
	}
	cfg, err := load.LoadConfig(os.Getenv, os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration rejected:", err)
		os.Exit(1)
	}
	if cfg.Players != 2 || cfg.AuthMode != load.AuthNakama || cfg.JoinMode != load.JoinGateway ||
		!cfg.GatewayTLS || cfg.GatewayTLSInsecure || cfg.GatewayCA != os.Getenv("SOAK_CA_FILE") ||
		!cfg.Sealed || cfg.Movement != "still" || cfg.Attack != "off" {
		fail("leg-f safety configuration mismatch")
	}
	if os.Getenv("SOAK_DRY_RUN") == "1" {
		fmt.Println("leg-f peer configuration accepted; dry run, no network")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { bufio.NewReader(os.Stdin).ReadString('\n'); cancel() }()
	result, err := load.NewRunner(cfg, os.Stdout).Run(ctx)
	if err != nil {
		fail("runner interrupted or failed; private diagnostics retained separately")
	}
	f, err := os.Create(cfg.JSONOut)
	if err != nil {
		fail("result file unavailable")
	}
	defer f.Close()
	if err := load.WriteJSON(f, []*load.Result{result}); err != nil {
		fail("result write failed")
	}
	fmt.Println("leg-f peers finished; result written outside repository")
}

func fail(message string) { fmt.Fprintln(os.Stderr, message); os.Exit(1) }
