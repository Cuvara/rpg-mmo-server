package load

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/sealed"
)

var errSequenceNotIncreasing = errors.New("sealed sequence did not strictly increase")

// newSealedPair returns an outbound and an inbound session keyed identically,
// standing in for the harness side and the game-server side of one direction.
func newSealedPair(t *testing.T) (out, in *sealed.Session) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	mk := func() *sealed.Session {
		aead, err := sealed.NewAEAD(key)
		if err != nil {
			t.Fatalf("NewAEAD: %v", err)
		}
		s, err := sealed.NewSession(aead, sealed.NewStrictMonotonic(),
			sealed.TransportGuarantees{OrderedDelivery: true})
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		return s
	}
	return mk(), mk()
}

// A sealed player is written from several goroutines at once: the input writer,
// the reader's pong reply and its resync request. Run d1-20261209-p025 lost a
// player to this: the server logged "Sealed frame rejected ... replayed=1"
// because sealed.Session.Seal is not safe for concurrent use and sequence n+1
// could reach the wire before n.
//
// This drives concurrent sends through one sealed player over net.Pipe and opens
// every frame with a matching inbound session whose strict validator rejects any
// reordered, repeated or unauthenticated frame. Without the per-player send lock
// it fails, and -race flags the unsynchronised sendSeq / seal buffer.
func TestSealedSendIsSerialisedAcrossGoroutines(t *testing.T) {
	tests := []struct {
		name       string
		enc        messages.Encoding
		goroutines int
		perRoutine int
	}{
		{"proto three senders", messages.EncodingProto, 3, 200},
		{"proto many senders", messages.EncodingProto, 16, 100},
		{"json three senders", messages.EncodingJSON, 3, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outSess, inSess := newSealedPair(t)
			client, server := net.Pipe()
			defer server.Close()

			p := &player{
				cfg:       Config{Encoding: tt.enc, Timeout: 10 * time.Second, Players: 1},
				gsConn:    client,
				sealedOut: outSess,
			}

			total := tt.goroutines * tt.perRoutine

			type result struct {
				frames int
				last   uint64
				err    error
			}
			done := make(chan result, 1)
			go func() {
				var res result
				var lenBuf [4]byte
				for {
					if _, err := io.ReadFull(server, lenBuf[:]); err != nil {
						if err != io.EOF {
							res.err = err
						}
						break
					}
					body := make([]byte, binary.BigEndian.Uint32(lenBuf[:]))
					if _, err := io.ReadFull(server, body); err != nil {
						res.err = err
						break
					}
					plain, err := inSess.Open(body)
					if err != nil {
						res.err = err
						break
					}
					if _, err := messages.DecodeBody(plain); err != nil {
						res.err = err
						break
					}
					seq := inSess.HighestReceived()
					if res.frames > 0 && seq <= res.last {
						res.err = errSequenceNotIncreasing
						break
					}
					res.last = seq
					res.frames++
				}
				// Keep draining so a writer is never left blocked after a failure.
				_, _ = io.Copy(io.Discard, server)
				done <- res
			}()

			var wg sync.WaitGroup
			errs := make(chan error, tt.goroutines)
			start := make(chan struct{})
			for g := range tt.goroutines {
				wg.Go(func() {
					<-start
					for i := range tt.perRoutine {
						env, err := messages.NewEnvelopeAs(tt.enc, messages.MsgPong,
							messages.PongMessage{Timestamp: int64(i), ServerTime: int64(g)})
						if err != nil {
							errs <- err
							return
						}
						if err := p.send(client, env); err != nil {
							errs <- err
							return
						}
					}
				})
			}
			close(start)
			wg.Wait()
			client.Close()
			close(errs)
			for err := range errs {
				t.Fatalf("send: %v", err)
			}

			res := <-done
			if res.err != nil {
				t.Fatalf("receiver rejected a frame after %d accepted: %v", res.frames, res.err)
			}
			if res.frames != total {
				t.Fatalf("receiver accepted %d frames, want %d", res.frames, total)
			}
			if want := uint64(total - 1); res.last != want {
				t.Fatalf("last sequence = %d, want %d (every sequence used exactly once)", res.last, want)
			}
		})
	}
}
