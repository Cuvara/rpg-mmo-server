package main

import (
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/moderation"
	"github.com/duycuong/rpg-mmo/gateway/server"
)

func TestParseModerationSettings(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    moderationSettings
		wantErr bool
	}{
		{
			name: "defaults",
			env:  nil,
			want: moderationSettings{Poll: moderation.DefaultPollInterval, Timeout: server.DefaultModerationTimeout},
		},
		{
			name: "explicit open",
			env:  map[string]string{EnvModerationFail: "open"},
			want: moderationSettings{Poll: moderation.DefaultPollInterval, Timeout: server.DefaultModerationTimeout},
		},
		{
			name: "closed",
			env:  map[string]string{EnvModerationFail: "closed"},
			want: moderationSettings{FailClosed: true, Poll: moderation.DefaultPollInterval, Timeout: server.DefaultModerationTimeout},
		},
		{
			name: "closed is case and space insensitive",
			env:  map[string]string{EnvModerationFail: " Closed "},
			want: moderationSettings{FailClosed: true, Poll: moderation.DefaultPollInterval, Timeout: server.DefaultModerationTimeout},
		},
		{
			name: "custom durations",
			env:  map[string]string{EnvModerationPoll: "2s", EnvModerationTimeout: "750ms"},
			want: moderationSettings{Poll: 2 * time.Second, Timeout: 750 * time.Millisecond},
		},
		{name: "unknown fail policy", env: map[string]string{EnvModerationFail: "maybe"}, wantErr: true},
		{name: "fail policy typo", env: map[string]string{EnvModerationFail: "close"}, wantErr: true},
		{name: "poll not a duration", env: map[string]string{EnvModerationPoll: "soon"}, wantErr: true},
		{name: "poll without unit", env: map[string]string{EnvModerationPoll: "5"}, wantErr: true},
		{name: "poll zero", env: map[string]string{EnvModerationPoll: "0s"}, wantErr: true},
		{name: "poll negative", env: map[string]string{EnvModerationPoll: "-5s"}, wantErr: true},
		{name: "timeout not a duration", env: map[string]string{EnvModerationTimeout: "fast"}, wantErr: true},
		{name: "timeout zero", env: map[string]string{EnvModerationTimeout: "0"}, wantErr: true},
		{name: "timeout negative", env: map[string]string{EnvModerationTimeout: "-1s"}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseModerationSettings(func(k string) string { return tc.env[k] })
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseModerationSettings(%v) = %+v, want an error", tc.env, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseModerationSettings(%v) error: %v", tc.env, err)
			}
			if got != tc.want {
				t.Fatalf("parseModerationSettings(%v) = %+v, want %+v", tc.env, got, tc.want)
			}
		})
	}
}

func TestModerationSettingsPolicyAndClientTimeout(t *testing.T) {
	s := moderationSettings{FailClosed: true, Timeout: 500 * time.Millisecond}
	if p := s.policy(); !p.FailClosed || p.Timeout != 500*time.Millisecond {
		t.Fatalf("policy() = %+v, want fail closed with 500ms", p)
	}
	if got := s.clientTimeout(); got != moderation.DefaultClientTimeout {
		t.Fatalf("clientTimeout() = %v, want the client default %v when the check deadline is shorter", got, moderation.DefaultClientTimeout)
	}
	long := moderationSettings{Timeout: 10 * time.Second}
	if got := long.clientTimeout(); got != 10*time.Second {
		t.Fatalf("clientTimeout() = %v, want 10s when the check deadline is longer", got)
	}
}
