package analytics

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// validKeyHex is the plan's cross-language key, bytes 0x00..0x1f.
const validKeyHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func vectorKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i)
	}
	return k
}

func TestConfigFromEnv(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		wantErr     bool
		wantEnabled bool
		wantMaxLen  int64
	}{
		{name: "empty env is disabled", env: map[string]string{}, wantMaxLen: DefaultMaxLen},
		{name: "nil env is disabled", env: nil, wantMaxLen: DefaultMaxLen},
		{name: "addr without key is disabled", env: map[string]string{EnvRedisAddr: "redis:6379"}, wantMaxLen: DefaultMaxLen},
		{name: "key without addr is disabled", env: map[string]string{EnvPlayerKey: validKeyHex}, wantMaxLen: DefaultMaxLen},
		{name: "addr and key enabled", env: map[string]string{EnvRedisAddr: "redis:6379", EnvPlayerKey: validKeyHex}, wantEnabled: true, wantMaxLen: DefaultMaxLen},
		{name: "explicit maxlen", env: map[string]string{EnvRedisAddr: "redis:6379", EnvPlayerKey: validKeyHex, EnvStreamMaxLen: "5000"}, wantEnabled: true, wantMaxLen: 5000},
		{name: "maxlen lower bound", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex, EnvStreamMaxLen: "1000"}, wantEnabled: true, wantMaxLen: 1000},
		{name: "maxlen upper bound", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex, EnvStreamMaxLen: "1000000"}, wantEnabled: true, wantMaxLen: 1000000},
		{name: "key 63 chars", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex[:63]}, wantErr: true},
		{name: "key 65 chars", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex + "0"}, wantErr: true},
		{name: "key uppercase", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: strings.ToUpper(validKeyHex)}, wantErr: true},
		{name: "key non-hex", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: "g" + validKeyHex[1:]}, wantErr: true},
		{name: "bad key fails even without addr", env: map[string]string{EnvPlayerKey: "zz"}, wantErr: true},
		{name: "maxlen not integer", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex, EnvStreamMaxLen: "lots"}, wantErr: true},
		{name: "maxlen below range", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex, EnvStreamMaxLen: "999"}, wantErr: true},
		{name: "maxlen above range", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex, EnvStreamMaxLen: "1000001"}, wantErr: true},
		{name: "maxlen negative", env: map[string]string{EnvRedisAddr: "r:1", EnvPlayerKey: validKeyHex, EnvStreamMaxLen: "-1"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ConfigFromEnv(tt.env)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ConfigFromEnv() error = nil, want an error")
				}
				if k := tt.env[EnvPlayerKey]; k != "" && strings.Contains(err.Error(), k) {
					t.Fatalf("error text contains the key: %q", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("ConfigFromEnv() error = %v", err)
			}
			if got := cfg.Enabled(); got != tt.wantEnabled {
				t.Fatalf("Enabled() = %v, want %v", got, tt.wantEnabled)
			}
			if cfg.MaxLen != tt.wantMaxLen {
				t.Fatalf("MaxLen = %d, want %d", cfg.MaxLen, tt.wantMaxLen)
			}
			if tt.env[EnvPlayerKey] == validKeyHex && !bytes.Equal(cfg.PlayerKey, vectorKey()) {
				t.Fatalf("PlayerKey = %x, want %x", cfg.PlayerKey, vectorKey())
			}
		})
	}
}

func TestConfigStringRedactsSecrets(t *testing.T) {
	cfg, err := ConfigFromEnv(map[string]string{
		EnvRedisAddr:     "redis:6379",
		EnvRedisPassword: "s3cret-pass",
		EnvPlayerKey:     validKeyHex,
	})
	if err != nil {
		t.Fatalf("ConfigFromEnv: %v", err)
	}
	for _, format := range []string{"%v", "%s", "%+v", "%#v"} {
		out := fmt.Sprintf(format, cfg)
		if strings.Contains(out, "s3cret-pass") || strings.Contains(out, validKeyHex) || strings.Contains(out, "[0 1 2 3") {
			t.Fatalf("%s leaks a secret: %s", format, out)
		}
		if !strings.Contains(out, "redis:6379") {
			t.Fatalf("%s lost the address: %s", format, out)
		}
	}
}
