package analytics

import (
	"crypto/rand"
	"fmt"
	"io"
	"time"
)

// newUUIDv7 returns a lowercase RFC 9562 version 7 UUID: a 48-bit big-endian
// Unix millisecond timestamp, version 7, 12 random bits, variant 10 and 62
// random bits, the random part read from crypto/rand.
func newUUIDv7(now time.Time) (string, error) {
	return uuidV7From(now, rand.Reader)
}

// uuidV7From is newUUIDv7 with an explicit entropy source, for tests.
func uuidV7From(now time.Time, r io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(r, b[6:]); err != nil {
		return "", fmt.Errorf("analytics: read uuid entropy: %w", err)
	}
	ms := uint64(now.UnixMilli())
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b), nil
}
