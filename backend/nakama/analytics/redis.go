package analytics

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// Writer is the Redis seam: append one entry with the fields type and payload
// to stream, trimmed with MAXLEN ~ maxLen. Implementations must honour ctx's
// deadline where they can.
type Writer interface {
	XAdd(ctx context.Context, stream string, maxLen int64, eventType, payload string) error
}

// Network bounds of the production writer. They bound the drain goroutine,
// never a caller of Login or Purchase.
const (
	// DialTimeout bounds one TCP connect.
	DialTimeout = 500 * time.Millisecond
	// CommandTimeout is the read/write deadline of one command (AUTH or XADD).
	CommandTimeout = 500 * time.Millisecond
)

// ErrWriterClosed is returned by RedisWriter.XAdd after Close.
var ErrWriterClosed = errors.New("analytics: redis writer closed")

// RedisWriter is a minimal RESP2 client that only sends AUTH and XADD.
//
// It is hand-written on purpose: the Nakama plugin ABI lock requires every
// package that Nakama itself also links to match Nakama's version exactly, and
// a third-party Redis library would add such packages. This client links only
// the standard library.
//
// One connection is reused. On any error it is closed and the next call
// redials. Calls are serialised; the emitter has a single drain goroutine.
type RedisWriter struct {
	addr     string
	password string
	dialer   net.Dialer

	io sync.Mutex // serialises commands; guards rd

	mu     sync.Mutex // guards conn and closed
	conn   net.Conn
	closed bool
	rd     *bufio.Reader
}

// NewRedisWriter returns a writer for addr (host:port). A non-empty password is
// sent with AUTH on every new connection. It does not dial until the first XAdd.
func NewRedisWriter(addr, password string) *RedisWriter {
	return &RedisWriter{
		addr:     addr,
		password: password,
		dialer:   net.Dialer{Timeout: DialTimeout},
	}
}

// XAdd sends XADD <stream> MAXLEN ~ <maxLen> * type <eventType> payload <payload>.
// It waits at most DialTimeout to connect, CommandTimeout for AUTH on a new
// connection and CommandTimeout for the XADD, each shortened by ctx's deadline.
func (w *RedisWriter) XAdd(ctx context.Context, stream string, maxLen int64, eventType, payload string) error {
	w.io.Lock()
	defer w.io.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	conn, err := w.connect(ctx)
	if err != nil {
		return err
	}
	_, err = w.do(ctx, conn, "XADD", stream, "MAXLEN", "~", strconv.FormatInt(maxLen, 10), "*",
		"type", eventType, "payload", payload)
	if err != nil {
		w.drop(conn)
		return fmt.Errorf("analytics: xadd %s: %w", stream, err)
	}
	return nil
}

// Close closes the current connection; a blocked command returns at once.
// Later XAdd calls return ErrWriterClosed.
func (w *RedisWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.conn != nil {
		err := w.conn.Close()
		w.conn = nil
		return err
	}
	return nil
}

// connect returns the live connection or dials a new one (and AUTHs). The
// caller holds w.io.
func (w *RedisWriter) connect(ctx context.Context) (net.Conn, error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil, ErrWriterClosed
	}
	if w.conn != nil {
		c := w.conn
		w.mu.Unlock()
		return c, nil
	}
	w.mu.Unlock()

	dctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	c, err := w.dialer.DialContext(dctx, "tcp", w.addr)
	if err != nil {
		return nil, fmt.Errorf("analytics: dial redis %s: %w", w.addr, err)
	}
	w.rd = bufio.NewReader(c)

	if w.password != "" {
		if _, err := w.do(ctx, c, "AUTH", w.password); err != nil {
			_ = c.Close()
			// The reply text of a failed AUTH never contains the password.
			return nil, fmt.Errorf("analytics: redis auth: %w", err)
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		_ = c.Close()
		return nil, ErrWriterClosed
	}
	w.conn = c
	return c, nil
}

// drop closes conn if it is still the current connection, so the next call
// redials.
func (w *RedisWriter) drop(conn net.Conn) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = conn.Close()
	if w.conn == conn {
		w.conn = nil
	}
}

// do writes one command and reads one reply within CommandTimeout (or ctx's
// earlier deadline). The caller holds w.io.
func (w *RedisWriter) do(ctx context.Context, conn net.Conn, args ...string) (string, error) {
	deadline := time.Now().Add(CommandTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return "", err
	}
	if _, err := conn.Write(encodeCommand(args)); err != nil {
		return "", err
	}
	return readReply(w.rd)
}

// encodeCommand encodes args as a RESP2 array of bulk strings.
func encodeCommand(args []string) []byte {
	n := 16
	for _, a := range args {
		n += len(a) + 16
	}
	b := make([]byte, 0, n)
	b = append(b, '*')
	b = strconv.AppendInt(b, int64(len(args)), 10)
	b = append(b, '\r', '\n')
	for _, a := range args {
		b = append(b, '$')
		b = strconv.AppendInt(b, int64(len(a)), 10)
		b = append(b, '\r', '\n')
		b = append(b, a...)
		b = append(b, '\r', '\n')
	}
	return b
}

// redisError is a RESP error reply ("-ERR ...").
type redisError string

func (e redisError) Error() string { return "redis: " + string(e) }

// maxBulkLen bounds a bulk reply; an XADD id is a few dozen bytes.
const maxBulkLen = 1 << 16

// readReply reads one RESP2 reply. Simple strings, integers and bulk strings
// are returned as text; an error reply is a redisError. Arrays are not
// expected from AUTH or XADD and are rejected.
func readReply(r *bufio.Reader) (string, error) {
	line, err := readLine(r)
	if err != nil {
		return "", err
	}
	if len(line) == 0 {
		return "", errors.New("redis: empty reply line")
	}
	switch line[0] {
	case '+', ':':
		return line[1:], nil
	case '-':
		return "", redisError(line[1:])
	case '$':
		n, err := strconv.Atoi(line[1:])
		if err != nil {
			return "", fmt.Errorf("redis: bad bulk length %q", line[1:])
		}
		if n < 0 {
			return "", errors.New("redis: nil reply")
		}
		if n > maxBulkLen {
			return "", fmt.Errorf("redis: bulk reply too long (%d bytes)", n)
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		if buf[n] != '\r' || buf[n+1] != '\n' {
			return "", errors.New("redis: bulk reply not terminated by CRLF")
		}
		return string(buf[:n]), nil
	default:
		return "", fmt.Errorf("redis: unexpected reply type %q", line[0])
	}
}

// readLine reads one CRLF-terminated line without the terminator.
func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	if len(line) < 2 || line[len(line)-2] != '\r' {
		return "", errors.New("redis: reply line not terminated by CRLF")
	}
	return line[:len(line)-2], nil
}
