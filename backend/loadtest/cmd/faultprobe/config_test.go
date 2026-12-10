package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestParseConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		args    []string
		wantErr string
		check   func(t *testing.T, c Config)
	}{
		{
			name: "defaults",
			check: func(t *testing.T, c Config) {
				if c.GatewayAddr != defaultGatewayAddr || c.GameServerAddr != defaultGameServerAddr || c.ServerID != defaultServerID {
					t.Errorf("addresses: %+v", c)
				}
				if len(c.Cases) != len(allCases()) {
					t.Errorf("default should select every case, got %d", len(c.Cases))
				}
				if c.GatewayConnsPerMn != defaultGatewayConnsPerMin || c.KCPSessionsPerMin != defaultKCPSessionsPerMin {
					t.Errorf("pacing defaults changed: %v %v", c.GatewayConnsPerMn, c.KCPSessionsPerMin)
				}
				if !strings.HasPrefix(c.RunID, "fp-") {
					t.Errorf("run id %q", c.RunID)
				}
			},
		},
		{
			name: "env secrets and addresses",
			env: map[string]string{
				"GATEWAY_ADDR": "10.0.0.1:8000", "GAMESERVER_PUBLIC_ADDR": "10.0.0.2:9200", "GAMESERVER_ID": "gs-x",
				"JWT_SECRET": "jwt", "TRANSPORT_KEY": "k",
			},
			check: func(t *testing.T, c Config) {
				if c.GatewayAddr != "10.0.0.1:8000" || c.GameServerAddr != "10.0.0.2:9200" || c.ServerID != "gs-x" {
					t.Errorf("env addresses not applied: %+v", c.settings())
				}
				if c.JoinTokenSecret != "jwt" {
					t.Error("join secret should default to the JWT secret")
				}
				if c.TransportKey != "k" {
					t.Error("transport key not read from env")
				}
			},
		},
		{
			name: "join secret from env wins over the JWT default",
			env:  map[string]string{"JWT_SECRET": "jwt", "JOIN_TOKEN_SECRET": "join"},
			check: func(t *testing.T, c Config) {
				if c.JoinTokenSecret != "join" {
					t.Error("JOIN_TOKEN_SECRET ignored")
				}
			},
		},
		{
			name: "case groups and skip",
			args: []string{"-cases", "gateway,kcp-oversize-datagram", "-skip", "gw-oversized-frame"},
			check: func(t *testing.T, c Config) {
				if slices.Contains(c.Cases, "gw-oversized-frame") {
					t.Error("skip ignored")
				}
				if !slices.Contains(c.Cases, "gw-garbage-body") || !slices.Contains(c.Cases, "kcp-oversize-datagram") {
					t.Errorf("selection: %v", c.Cases)
				}
				if slices.Contains(c.Cases, "kcp-garbage-datagrams") {
					t.Error("unselected kcp case included")
				}
			},
		},
		{
			name: "sealed group",
			args: []string{"-cases", "sealed"},
			check: func(t *testing.T, c Config) {
				for _, n := range c.Cases {
					if !strings.HasPrefix(n, "kcp-sealed-") {
						t.Errorf("non-sealed case %s in the sealed group", n)
					}
				}
				if len(c.Cases) != 4 {
					t.Errorf("sealed group has %d cases, want 4", len(c.Cases))
				}
			},
		},
		{
			name: "tls with CA-less insecure",
			args: []string{"-gateway-tls", "-gateway-tls-insecure"},
			check: func(t *testing.T, c Config) {
				tc, err := c.tlsConfig()
				if err != nil || tc == nil || !tc.InsecureSkipVerify || tc.ServerName != "127.0.0.1" {
					t.Errorf("tls config: %+v, %v", tc, err)
				}
			},
		},
		{name: "unknown case", args: []string{"-cases", "nope"}, wantErr: "unknown case"},
		{name: "everything skipped", args: []string{"-cases", "gateway", "-skip", "gateway"}, wantErr: "no case selected"},
		{name: "join gateway refused", args: []string{"-join", "gateway"}, wantErr: "only direct"},
		{name: "tls flag without tls", args: []string{"-gateway-tls-insecure"}, wantErr: "need -gateway-tls"},
		{name: "insecure and CA exclusive", args: []string{"-gateway-tls", "-gateway-tls-insecure", "-gateway-ca", "x.pem"}, wantErr: "exclusive"},
		{name: "bad address", args: []string{"-gameserver-addr", "nohost"}, wantErr: "-gameserver-addr"},
		{name: "bad metrics url", args: []string{"-gameserver-metrics", "ftp://x/metrics"}, wantErr: "http(s) URL"},
		{name: "datagram flood refused", args: []string{"-datagram-interval", "1ms"}, wantErr: "not a flood tool"},
		{name: "gateway rate cap", args: []string{"-gateway-conns-per-min", "600"}, wantErr: "-gateway-conns-per-min"},
		{name: "kcp rate cap", args: []string{"-kcp-sessions-per-min", "0"}, wantErr: "-kcp-sessions-per-min"},
		{name: "zero observe", args: []string{"-observe", "0s"}, wantErr: "-observe"},
		{name: "bad encoding", args: []string{"-encoding", "xml"}, wantErr: "-encoding"},
		{name: "bad regexp", args: []string{"-metrics-match", "("}, wantErr: "-metrics-match"},
		{name: "positional args", args: []string{"extra"}, wantErr: "unexpected arguments"},
		{name: "help", args: []string{"-h"}, wantErr: "usage of faultprobe"},
		{name: "list skips validation", args: []string{"-list", "-join", "gateway"}, check: func(t *testing.T, c Config) {
			if !c.List {
				t.Error("list not set")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := tt.env
			if env == nil {
				env = map[string]string{}
			}
			c, err := parseConfig(envMap(env), tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.check != nil {
				tt.check(t, c)
			}
		})
	}
}

// Secrets must never reach the report.
func TestSettingsCarryNoSecrets(t *testing.T) {
	c, err := parseConfig(envMap(map[string]string{
		"JWT_SECRET": "jwt-SECRET-value", "JOIN_TOKEN_SECRET": "join-SECRET-value", "TRANSPORT_KEY": "key-SECRET-value",
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(Report{Settings: c.settings(), StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "SECRET-value") {
		t.Fatalf("a secret leaked into the report: %s", data)
	}
	s := c.settings()
	if !s.JWTSecretSet || !s.JoinSecretSet || !s.TransportKeySet {
		t.Fatalf("secret presence flags wrong: %+v", s)
	}
}

func TestCaseTableIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range allCases() {
		if seen[d.Name] {
			t.Errorf("duplicate case %s", d.Name)
		}
		seen[d.Name] = true
		if d.Hop != hopGateway && d.Hop != hopKCP {
			t.Errorf("%s: hop %q", d.Name, d.Hop)
		}
		if !strings.HasPrefix(d.Name, map[string]string{hopGateway: "gw-", hopKCP: "kcp-"}[d.Hop]) {
			t.Errorf("%s: name does not start with its hop", d.Name)
		}
		if len(d.Expect) == 0 || d.CleanReject == "" || d.Summary == "" || d.run == nil {
			t.Errorf("%s: incomplete definition", d.Name)
		}
		if slices.Contains(d.Expect, OutcomeAnswered) {
			t.Errorf("%s: 'answered' can never be a clean reject", d.Name)
		}
	}
	// The acceptance list of the task: every family is present on its hop.
	for _, want := range []string{
		"gw-truncated-frame", "gw-bad-length-zero", "gw-bad-length-huge", "gw-bad-length-over-max",
		"gw-garbage-body", "gw-oversized-frame", "gw-garbage-after-auth",
		"kcp-garbage-datagrams", "kcp-truncated-segment", "kcp-truncated-frame", "kcp-bad-length-zero",
		"kcp-oversized-frame", "kcp-garbage-after-join", "kcp-sealed-replay-frame",
		"kcp-sealed-replay-datagram", "kcp-sealed-flipped-byte", "kcp-sealed-plaintext",
	} {
		if !seen[want] {
			t.Errorf("missing case %s", want)
		}
	}
}
