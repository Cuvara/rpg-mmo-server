package analytics

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
)

func TestEncodeCommand(t *testing.T) {
	got := string(encodeCommand([]string{"XADD", "s", "", "héllo"}))
	want := "*4\r\n$4\r\nXADD\r\n$1\r\ns\r\n$0\r\n\r\n$6\r\nhéllo\r\n"
	if got != want {
		t.Fatalf("encodeCommand = %q, want %q", got, want)
	}
}

func TestReadReply(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
		isRedis bool
	}{
		{name: "simple", in: "+OK\r\n", want: "OK"},
		{name: "integer", in: ":5\r\n", want: "5"},
		{name: "bulk", in: "$15\r\n1700000000000-0\r\n", want: "1700000000000-0"},
		{name: "empty bulk", in: "$0\r\n\r\n", want: ""},
		{name: "error", in: "-WRONGPASS invalid\r\n", wantErr: true, isRedis: true},
		{name: "nil bulk", in: "$-1\r\n", wantErr: true},
		{name: "bad length", in: "$x\r\n", wantErr: true},
		{name: "too long", in: "$99999999\r\n", wantErr: true},
		{name: "truncated bulk", in: "$5\r\nab", wantErr: true},
		{name: "bulk without crlf", in: "$2\r\nabcd", wantErr: true},
		{name: "array rejected", in: "*1\r\n$1\r\na\r\n", wantErr: true},
		{name: "no crlf", in: "+OK\n", wantErr: true},
		{name: "eof", in: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readReply(bufio.NewReader(strings.NewReader(tt.in)))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("readReply() = %q, want an error", got)
				}
				var re redisError
				if errors.As(err, &re) != tt.isRedis {
					t.Fatalf("redisError = %v, want %v (err %v)", !tt.isRedis, tt.isRedis, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("readReply() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestRedisWriterRedialsAfterError(t *testing.T) {
	mr := miniredis.RunT(t)
	w := NewRedisWriter(mr.Addr(), "")
	t.Cleanup(func() { _ = w.Close() })
	ctx := context.Background()

	if err := w.XAdd(ctx, "events:analytics", 100, "login", "{}"); err != nil {
		t.Fatalf("first XAdd: %v", err)
	}
	// Restart drops the server side of the reused connection.
	mr.Close()
	if err := mr.Restart(); err != nil {
		t.Fatalf("restart: %v", err)
	}
	// The first call after the restart may fail on the dead connection; the
	// writer then redials, so a second call succeeds.
	if err := w.XAdd(ctx, "events:analytics", 100, "login", "{}"); err != nil {
		if err := w.XAdd(ctx, "events:analytics", 100, "login", "{}"); err != nil {
			t.Fatalf("XAdd after redial: %v", err)
		}
	}
	entries, err := mr.Stream("events:analytics")
	if err != nil || len(entries) == 0 {
		t.Fatalf("stream after restart: %d entries, err %v", len(entries), err)
	}
}

func TestRedisWriterClosed(t *testing.T) {
	mr := miniredis.RunT(t)
	w := NewRedisWriter(mr.Addr(), "")
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := w.XAdd(context.Background(), "s", 10, "t", "p"); !errors.Is(err, ErrWriterClosed) {
		t.Fatalf("XAdd after Close = %v, want ErrWriterClosed", err)
	}
}

func TestRedisWriterHonoursCancelledContext(t *testing.T) {
	mr := miniredis.RunT(t)
	w := NewRedisWriter(mr.Addr(), "")
	t.Cleanup(func() { _ = w.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.XAdd(ctx, "s", 10, "t", "p"); !errors.Is(err, context.Canceled) {
		t.Fatalf("XAdd with a cancelled ctx = %v, want context.Canceled", err)
	}
}
