package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestJudge(t *testing.T) {
	def := caseDef{Name: "x", Expect: []Outcome{OutcomeClosed, OutcomeErrorReply}}
	healthy := healthResult{Checked: true, OK: true}
	tests := []struct {
		name       string
		obs        Outcome
		health     healthResult
		overruns   float64
		known      bool
		allow      int
		want       Verdict
		wantReason string
	}{
		{"clean and healthy", OutcomeClosed, healthy, 0, true, 0, VerdictPass, "clean reject"},
		{"error reply also clean", OutcomeErrorReply, healthy, 0, false, 0, VerdictPass, ""},
		{"server kept it open", OutcomeHeldOpen, healthy, 0, true, 0, VerdictFail, "expected closed|error_reply"},
		{"server accepted garbage", OutcomeAnswered, healthy, 0, true, 0, VerdictFail, "outcome answered"},
		{"unhealthy after a clean reject", OutcomeClosed, healthResult{Checked: true, Detail: "join refused"}, 0, true, 0, VerdictFail, "unhealthy"},
		{"overrun during the case", OutcomeClosed, healthy, 2, true, 0, VerdictFail, "tick_overruns"},
		{"overrun within allowance", OutcomeClosed, healthy, 2, true, 2, VerdictPass, ""},
		{"overruns unknown are not judged", OutcomeClosed, healthy, 99, false, 0, VerdictPass, ""},
		{"no health check", OutcomeClosed, healthResult{Detail: "no secret"}, 0, true, 0, VerdictInconclusive, "no post-case health check"},
		{"skipped", OutcomeSkipped, healthResult{}, 0, false, 0, VerdictSkipped, ""},
		{"probe error", OutcomeProbeError, healthy, 0, false, 0, VerdictError, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := judge(def, observation{Outcome: tt.obs}, tt.health, tt.overruns, tt.known, tt.allow)
			if got != tt.want {
				t.Fatalf("verdict %s (%s), want %s", got, reason, tt.want)
			}
			if tt.wantReason != "" && !strings.Contains(reason, tt.wantReason) {
				t.Fatalf("reason %q does not mention %q", reason, tt.wantReason)
			}
		})
	}
}

func TestClassifyTCP(t *testing.T) {
	ok := frameInfo{OKReply: true}
	refused := frameInfo{ErrorReply: true}
	ping := frameInfo{Desc: "ping"}
	tests := []struct {
		name string
		obs  tcpObservation
		want Outcome
	}{
		{"closed silently", tcpObservation{Closed: true}, OutcomeClosed},
		{"refused then closed", tcpObservation{Closed: true, Frames: []frameInfo{refused}}, OutcomeClosed},
		{"refused, still open", tcpObservation{Frames: []frameInfo{refused}}, OutcomeErrorReply},
		{"heartbeat only, still open", tcpObservation{Frames: []frameInfo{ping}}, OutcomeHeldOpen},
		{"nothing, still open", tcpObservation{}, OutcomeHeldOpen},
		{"accepted even though closed after", tcpObservation{Closed: true, Frames: []frameInfo{ok}}, OutcomeAnswered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyTCP(tt.obs); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestClassifyKCP(t *testing.T) {
	tests := []struct {
		name     string
		replies  []frameInfo
		answered bool
		want     Outcome
	}{
		{"silent and follow-up unanswered", nil, false, OutcomeSessionDead},
		{"snapshots drained, follow-up unanswered", []frameInfo{{Desc: "snapshot"}}, false, OutcomeSessionDead},
		{"refusal seen", []frameInfo{{ErrorReply: true}}, false, OutcomeErrorReply},
		{"follow-up answered", []frameInfo{{Desc: "snapshot"}}, true, OutcomeSessionAlive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyKCP(tt.replies, tt.answered); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestPacerSpacesEvents(t *testing.T) {
	now := time.Unix(0, 0)
	var slept []time.Duration
	p := newPacer(6) // one every 10 s
	p.now = func() time.Time { return now }
	p.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		now = now.Add(d)
		return nil
	}
	for range 3 {
		if err := p.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(slept) != 2 || slept[0] != 10*time.Second || slept[1] != 10*time.Second {
		t.Fatalf("slept %v, want [10s 10s]", slept)
	}
	// After a long idle gap the next event is immediate, with no burst credit.
	now = now.Add(time.Hour)
	slept = nil
	_ = p.Wait(context.Background())
	_ = p.Wait(context.Background())
	if len(slept) != 1 || slept[0] != 10*time.Second {
		t.Fatalf("after idle slept %v, want one 10s wait", slept)
	}
}

func TestPacerHonoursCancel(t *testing.T) {
	p := newPacer(1)
	ctx, cancel := context.WithCancel(context.Background())
	_ = p.Wait(ctx)
	cancel()
	if err := p.Wait(ctx); err == nil {
		t.Fatal("a cancelled wait returned nil")
	}
}
