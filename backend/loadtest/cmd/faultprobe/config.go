package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// Defaults match backend/loadtest/load/config.go and deploy/docker-compose.yml,
// so the probe and the load generator point at the same stack with the same env.
const (
	defaultGatewayAddr    = "127.0.0.1:8000"
	defaultGameServerAddr = "127.0.0.1:9200"
	defaultServerID       = "gs-dotnet-map_01"

	// defaultGatewayConnsPerMin stays below the gateway's own per-IP admission
	// limit (GATEWAY_CONN_RATE_PER_MIN, default 10/min with a burst of 10). A
	// probe that trips that limiter measures the limiter: the gateway closes a
	// rate-limited socket before reading a byte, which looks exactly like a
	// clean reject of whatever the case sent.
	defaultGatewayConnsPerMin = 8

	// defaultKCPSessionsPerMin stays below the game server's per-IP session cap
	// (GAMESERVER_KCP_MAX_SESSIONS_PER_IP, default 16). A session the server
	// did not close itself lingers in its table for the 60 s idle timeout, so
	// the pacer is per minute rather than per second.
	defaultKCPSessionsPerMin = 12

	// defaultMetricsMatch selects the series whose change across a case is
	// worth reporting: the server's rejection and drop counters, its session
	// and connection gauges, and tick overruns.
	defaultMetricsMatch = `^(gameserver_(tick_overruns_total|kcp_datagrams_dropped_total|kcp_sessions|kcp_sessions_created_total|kcp_sessions_rejected_total|kcp_sessions_closed_total|kcp_writes_rejected_total|handshakes_rejected_total|handshakes_pending|messages_rejected_total|inputs_dropped_total|players_online|connections)|gateway_(auth_total|connections_active|rate_limited_total|protocol_version_refused_total|unversioned_handshakes_total))(\{|$)`

	// maxDuration bounds every timing flag. Nothing here needs longer, and a
	// typo like -truncated-hold 5000 (meant as ms) should not hang a run.
	maxDuration = 5 * time.Minute
)

// Config is the resolved probe configuration. Secret fields are tagged `json:"-"`
// and are never printed or written to a report.
type Config struct {
	GatewayAddr        string
	GatewayTLS         bool
	GatewayTLSInsecure bool
	GatewayCAFile      string
	GatewayServerName  string

	GameServerAddr string
	ServerID       string
	GameID         string
	JoinMode       string
	Sealed         bool
	Encoding       messages.Encoding

	JWTSecret       string `json:"-"`
	JoinTokenSecret string `json:"-"`
	TransportKey    string `json:"-"`

	Cases []string

	Timeout           time.Duration
	Observe           time.Duration
	Settle            time.Duration
	TruncatedHold     time.Duration
	CaseInterval      time.Duration
	DatagramInterval  time.Duration
	GatewayConnsPerMn float64
	KCPSessionsPerMin float64

	GSMetricsURL string
	GWMetricsURL string
	GSStatusURL  string
	MetricsMatch *regexp.Regexp

	AllowOverruns int
	RunID         string
	Seed          uint64
	JSONOut       string
	Strict        bool
	List          bool
	Quiet         bool
}

// parseConfig builds a Config from environment defaults, then CLI flags.
// getenv is injected for tests.
func parseConfig(getenv func(string) string, args []string) (Config, error) {
	cfg := Config{
		GatewayAddr:       envOr(getenv, "GATEWAY_ADDR", defaultGatewayAddr),
		GameServerAddr:    envOr(getenv, "GAMESERVER_PUBLIC_ADDR", defaultGameServerAddr),
		ServerID:          envOr(getenv, "GAMESERVER_ID", defaultServerID),
		JoinMode:          "direct",
		JWTSecret:         getenv("JWT_SECRET"),
		JoinTokenSecret:   getenv("JOIN_TOKEN_SECRET"),
		TransportKey:      getenv("TRANSPORT_KEY"),
		Timeout:           5 * time.Second,
		Observe:           3 * time.Second,
		Settle:            time.Second,
		TruncatedHold:     6 * time.Second,
		CaseInterval:      2 * time.Second,
		DatagramInterval:  50 * time.Millisecond,
		GatewayConnsPerMn: defaultGatewayConnsPerMin,
		KCPSessionsPerMin: defaultKCPSessionsPerMin,
		Seed:              1,
		Encoding:          messages.EncodingProto,
	}

	var (
		cases, skip, encoding, metricsMatch string
		allowSecretFlags                    struct{ jwt, join, key string }
	)
	encoding = "proto"
	metricsMatch = defaultMetricsMatch

	fs := flag.NewFlagSet("faultprobe", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.GatewayAddr, "gateway-addr", cfg.GatewayAddr, "Gateway TCP address (env GATEWAY_ADDR). The only gateway address the probe dials")
	fs.BoolVar(&cfg.GatewayTLS, "gateway-tls", false, "Speak TLS to the gateway (ADR-23; the cloud stack runs it)")
	fs.BoolVar(&cfg.GatewayTLSInsecure, "gateway-tls-insecure", false, "Skip gateway certificate verification (needs -gateway-tls)")
	fs.StringVar(&cfg.GatewayCAFile, "gateway-ca", "", "PEM CA bundle that signs the gateway certificate (needs -gateway-tls)")
	fs.StringVar(&cfg.GatewayServerName, "gateway-server-name", "", "TLS server name (default: the host part of -gateway-addr)")
	fs.StringVar(&cfg.GameServerAddr, "gameserver-addr", cfg.GameServerAddr, "Game server KCP/UDP address (env GAMESERVER_PUBLIC_ADDR). The only game-server address the probe dials")
	fs.StringVar(&cfg.ServerID, "server-id", cfg.ServerID, "Game server id for the join token's sid claim (env GAMESERVER_ID)")
	fs.StringVar(&cfg.GameID, "game-id", "", "Game id for the join token's gid claim (ADR-33); empty = the default game, claim omitted")
	fs.StringVar(&cfg.JoinMode, "join", cfg.JoinMode, "Join path for the game-server hop: direct only (mints the join token from JOIN_TOKEN_SECRET; the probe never dials an address the gateway hands back)")
	fs.BoolVar(&cfg.Sealed, "sealed", false, "The game server runs GAMESERVER_SEALED=require: run the sealed handshake after join and enable the sealed cases")
	fs.StringVar(&encoding, "encoding", encoding, "Wire encoding of the legitimate frames: proto (default) or json")
	fs.StringVar(&allowSecretFlags.jwt, "jwt-secret", "", "Gateway HS256 secret; prefer env JWT_SECRET (a flag is visible in the process list)")
	fs.StringVar(&allowSecretFlags.join, "join-token-secret", "", "JOIN_TOKEN_SECRET; prefer the env var. Defaults to the JWT secret, as the server does")
	fs.StringVar(&allowSecretFlags.key, "transport-key", "", "KCP pre-shared TRANSPORT_KEY; prefer the env var. Empty = plaintext KCP")
	fs.StringVar(&cases, "cases", "all", "Comma-separated case names, or the groups all, gateway, kcp, sealed")
	fs.StringVar(&skip, "skip", "", "Comma-separated case names or groups to leave out")
	fs.DurationVar(&cfg.Timeout, "timeout", cfg.Timeout, "Per-operation network timeout (dial, TLS handshake, legitimate round trip)")
	fs.DurationVar(&cfg.Observe, "observe", cfg.Observe, "How long to watch for the server's reaction after a malformed send or a follow-up")
	fs.DurationVar(&cfg.Settle, "settle", cfg.Settle, "Drain time after a malformed send before the follow-up, so in-flight frames are not read as a reply")
	fs.DurationVar(&cfg.TruncatedHold, "truncated-hold", cfg.TruncatedHold, "How long a truncated frame is held open before the probe half-closes (gateway) or gives up (KCP). The game server's handshake deadline is 5 s; the gateway's auth deadline is 30 s")
	fs.DurationVar(&cfg.CaseInterval, "case-interval", cfg.CaseInterval, "Pause between cases")
	fs.DurationVar(&cfg.DatagramInterval, "datagram-interval", cfg.DatagramInterval, "Gap between raw datagrams in one case")
	fs.Float64Var(&cfg.GatewayConnsPerMn, "gateway-conns-per-min", cfg.GatewayConnsPerMn, "Gateway connections the probe opens per minute (keep below GATEWAY_CONN_RATE_PER_MIN)")
	fs.Float64Var(&cfg.KCPSessionsPerMin, "kcp-sessions-per-min", cfg.KCPSessionsPerMin, "KCP sessions the probe opens per minute (keep below GAMESERVER_KCP_MAX_SESSIONS_PER_IP)")
	fs.StringVar(&cfg.GSMetricsURL, "gameserver-metrics", "", "Game server /metrics URL to diff across each case ('' = skip)")
	fs.StringVar(&cfg.GWMetricsURL, "gateway-metrics", "", "Gateway /metrics URL to diff across each case ('' = skip)")
	fs.StringVar(&cfg.GSStatusURL, "gameserver-status", "", "Game server /status URL; numeric top-level fields that change across a case are reported ('' = skip)")
	fs.StringVar(&metricsMatch, "metrics-match", metricsMatch, "Regexp selecting which metric series are diffed")
	fs.IntVar(&cfg.AllowOverruns, "allow-overruns", 0, "gameserver_tick_overruns_total increase tolerated per case before it FAILs (the generator shares the host: ADR-7)")
	fs.StringVar(&cfg.RunID, "run-id", "", "Run id recorded in the report and in user ids (default: fp-<UTC timestamp>)")
	fs.Uint64Var(&cfg.Seed, "seed", cfg.Seed, "Seed for the random garbage datagrams, so a run is reproducible")
	fs.StringVar(&cfg.JSONOut, "json", "", "Write the JSON report to this path ('-' = stdout)")
	fs.BoolVar(&cfg.Strict, "strict", false, "Exit 3 when any case is FAIL or ERROR")
	fs.BoolVar(&cfg.List, "list", false, "Print the cases and what a clean reject means for each, then exit")
	fs.BoolVar(&cfg.Quiet, "quiet", false, "No per-case progress lines")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			var usage strings.Builder
			fs.SetOutput(&usage)
			fs.PrintDefaults()
			return Config{}, fmt.Errorf("usage of faultprobe:\n%s", usage.String())
		}
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	if allowSecretFlags.jwt != "" {
		cfg.JWTSecret = allowSecretFlags.jwt
	}
	if allowSecretFlags.join != "" {
		cfg.JoinTokenSecret = allowSecretFlags.join
	}
	if allowSecretFlags.key != "" {
		cfg.TransportKey = allowSecretFlags.key
	}
	if cfg.JoinTokenSecret == "" {
		cfg.JoinTokenSecret = cfg.JWTSecret
	}

	if cfg.List {
		return cfg, nil
	}

	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "proto", "protobuf":
		cfg.Encoding = messages.EncodingProto
	case "json":
		cfg.Encoding = messages.EncodingJSON
	default:
		return Config{}, fmt.Errorf("-encoding %q: want proto or json", encoding)
	}

	if cfg.JoinMode != "direct" {
		return Config{}, fmt.Errorf("-join %q: only direct is supported (the probe never dials an address it was not given)", cfg.JoinMode)
	}
	if (cfg.GatewayTLSInsecure || cfg.GatewayCAFile != "" || cfg.GatewayServerName != "") && !cfg.GatewayTLS {
		return Config{}, errors.New("-gateway-tls-insecure, -gateway-ca and -gateway-server-name need -gateway-tls")
	}
	if cfg.GatewayTLSInsecure && cfg.GatewayCAFile != "" {
		return Config{}, errors.New("-gateway-tls-insecure and -gateway-ca are exclusive")
	}
	for name, addr := range map[string]string{"-gateway-addr": cfg.GatewayAddr, "-gameserver-addr": cfg.GameServerAddr} {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return Config{}, fmt.Errorf("%s %q: %w", name, addr, err)
		}
	}
	for name, u := range map[string]string{"-gameserver-metrics": cfg.GSMetricsURL, "-gateway-metrics": cfg.GWMetricsURL, "-gameserver-status": cfg.GSStatusURL} {
		if u == "" {
			continue
		}
		pu, err := url.Parse(u)
		if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
			return Config{}, fmt.Errorf("%s %q: want an http(s) URL", name, u)
		}
	}
	for name, d := range map[string]time.Duration{
		"-timeout": cfg.Timeout, "-observe": cfg.Observe, "-truncated-hold": cfg.TruncatedHold,
	} {
		if d <= 0 || d > maxDuration {
			return Config{}, fmt.Errorf("%s %s: want > 0 and <= %s", name, d, maxDuration)
		}
	}
	for name, d := range map[string]time.Duration{
		"-settle": cfg.Settle, "-case-interval": cfg.CaseInterval, "-datagram-interval": cfg.DatagramInterval,
	} {
		if d < 0 || d > maxDuration {
			return Config{}, fmt.Errorf("%s %s: want >= 0 and <= %s", name, d, maxDuration)
		}
	}
	// A floor on the datagram gap keeps this a probe rather than a flood
	// whatever the operator types.
	if cfg.DatagramInterval < 10*time.Millisecond {
		return Config{}, fmt.Errorf("-datagram-interval %s: the minimum is 10ms (this is not a flood tool)", cfg.DatagramInterval)
	}
	if cfg.GatewayConnsPerMn <= 0 || cfg.GatewayConnsPerMn > 60 {
		return Config{}, fmt.Errorf("-gateway-conns-per-min %v: want > 0 and <= 60", cfg.GatewayConnsPerMn)
	}
	if cfg.KCPSessionsPerMin <= 0 || cfg.KCPSessionsPerMin > 60 {
		return Config{}, fmt.Errorf("-kcp-sessions-per-min %v: want > 0 and <= 60", cfg.KCPSessionsPerMin)
	}
	if cfg.AllowOverruns < 0 {
		return Config{}, fmt.Errorf("-allow-overruns %d: want >= 0", cfg.AllowOverruns)
	}

	re, err := regexp.Compile(metricsMatch)
	if err != nil {
		return Config{}, fmt.Errorf("-metrics-match: %w", err)
	}
	cfg.MetricsMatch = re

	selected, err := selectCases(allCases(), cases, skip)
	if err != nil {
		return Config{}, err
	}
	cfg.Cases = selected

	if cfg.RunID == "" {
		cfg.RunID = "fp-" + time.Now().UTC().Format("20060102T150405Z")
	}
	return cfg, nil
}

// selectCases resolves -cases and -skip against the case table. Groups: all,
// gateway, kcp, sealed. An unknown name is an error rather than a silent no-op,
// so a typo cannot shrink a matrix row to nothing.
func selectCases(defs []caseDef, include, exclude string) ([]string, error) {
	expand := func(list string) (map[string]bool, error) {
		out := map[string]bool{}
		for _, raw := range strings.Split(list, ",") {
			name := strings.TrimSpace(raw)
			if name == "" {
				continue
			}
			matched := false
			for _, d := range defs {
				if name == "all" || name == d.Name || name == d.Hop || (name == "sealed" && d.NeedsSealed) {
					out[d.Name] = true
					matched = true
				}
			}
			if !matched {
				return nil, fmt.Errorf("unknown case %q (see -list)", name)
			}
		}
		return out, nil
	}
	in, err := expand(include)
	if err != nil {
		return nil, fmt.Errorf("-cases: %w", err)
	}
	out, err := expand(exclude)
	if err != nil {
		return nil, fmt.Errorf("-skip: %w", err)
	}
	var names []string
	for _, d := range defs {
		if in[d.Name] && !out[d.Name] {
			names = append(names, d.Name)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("no case selected")
	}
	return names, nil
}

// tlsConfig builds the client TLS configuration for the gateway hop.
func (c Config) tlsConfig() (*tls.Config, error) {
	if !c.GatewayTLS {
		return nil, nil
	}
	name := c.GatewayServerName
	if name == "" {
		host, _, err := net.SplitHostPort(c.GatewayAddr)
		if err != nil {
			return nil, err
		}
		name = host
	}
	tc := &tls.Config{
		ServerName: name,
		MinVersion: tls.VersionTLS12,
		// Insecure only on an explicit flag, for a self-signed test stack.
		InsecureSkipVerify: c.GatewayTLSInsecure, //nolint:gosec // operator opt-in
	}
	if c.GatewayCAFile != "" {
		pem, err := os.ReadFile(c.GatewayCAFile)
		if err != nil {
			return nil, fmt.Errorf("read -gateway-ca: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("-gateway-ca %s: no PEM certificate found", c.GatewayCAFile)
		}
		tc.RootCAs = pool
	}
	return tc, nil
}

// Settings is the non-secret part of the configuration, as recorded in the
// report. Secrets appear only as "is it set" booleans.
type Settings struct {
	GatewayAddr        string   `json:"gateway_addr"`
	GatewayTLS         bool     `json:"gateway_tls"`
	GatewayTLSInsecure bool     `json:"gateway_tls_insecure"`
	GatewayCAFile      string   `json:"gateway_ca_file,omitempty"`
	GameServerAddr     string   `json:"gameserver_addr"`
	ServerID           string   `json:"server_id"`
	GameID             string   `json:"game_id,omitempty"`
	JoinMode           string   `json:"join_mode"`
	Sealed             bool     `json:"sealed"`
	Encoding           string   `json:"encoding"`
	JWTSecretSet       bool     `json:"jwt_secret_set"`
	JoinSecretSet      bool     `json:"join_token_secret_set"`
	TransportKeySet    bool     `json:"transport_key_set"`
	Cases              []string `json:"cases"`
	TimeoutMS          int64    `json:"timeout_ms"`
	ObserveMS          int64    `json:"observe_ms"`
	SettleMS           int64    `json:"settle_ms"`
	TruncatedHoldMS    int64    `json:"truncated_hold_ms"`
	CaseIntervalMS     int64    `json:"case_interval_ms"`
	DatagramIntervalMS int64    `json:"datagram_interval_ms"`
	GatewayConnsPerMin float64  `json:"gateway_conns_per_min"`
	KCPSessionsPerMin  float64  `json:"kcp_sessions_per_min"`
	GSMetricsURL       string   `json:"gameserver_metrics_url,omitempty"`
	GWMetricsURL       string   `json:"gateway_metrics_url,omitempty"`
	GSStatusURL        string   `json:"gameserver_status_url,omitempty"`
	AllowOverruns      int      `json:"allow_overruns"`
	Seed               uint64   `json:"seed"`
}

func (c Config) settings() Settings {
	return Settings{
		GatewayAddr: c.GatewayAddr, GatewayTLS: c.GatewayTLS, GatewayTLSInsecure: c.GatewayTLSInsecure,
		GatewayCAFile: c.GatewayCAFile, GameServerAddr: c.GameServerAddr, ServerID: c.ServerID,
		GameID: c.GameID, JoinMode: c.JoinMode, Sealed: c.Sealed, Encoding: c.Encoding.String(),
		JWTSecretSet: c.JWTSecret != "", JoinSecretSet: c.JoinTokenSecret != "", TransportKeySet: c.TransportKey != "",
		Cases: c.Cases, TimeoutMS: c.Timeout.Milliseconds(), ObserveMS: c.Observe.Milliseconds(),
		SettleMS: c.Settle.Milliseconds(), TruncatedHoldMS: c.TruncatedHold.Milliseconds(),
		CaseIntervalMS: c.CaseInterval.Milliseconds(), DatagramIntervalMS: c.DatagramInterval.Milliseconds(),
		GatewayConnsPerMin: c.GatewayConnsPerMn, KCPSessionsPerMin: c.KCPSessionsPerMin,
		GSMetricsURL: c.GSMetricsURL, GWMetricsURL: c.GWMetricsURL, GSStatusURL: c.GSStatusURL,
		AllowOverruns: c.AllowOverruns, Seed: c.Seed,
	}
}

func envOr(getenv func(string) string, key, def string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return def
}
