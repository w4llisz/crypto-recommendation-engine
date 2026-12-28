package catalog

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

var errRedisReply = errors.New("invalid or unsuccessful Redis reply")

// RedisSnapshotCache is a development-only RESP2 adapter for GET and SET PX.
// It accepts literal loopback addresses only and opens one connection per operation.
// It is not a general-purpose Redis client.
type RedisSnapshotCache struct {
	addr string
}

var _ SnapshotCache = (*RedisSnapshotCache)(nil)

func NewRedisSnapshotCache(addr string) (*RedisSnapshotCache, error) {
	endpoint, err := netip.ParseAddrPort(addr)
	if err != nil || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 {
		return nil, errors.New("Redis requires a literal loopback address and port")
	}
	return &RedisSnapshotCache{addr: endpoint.String()}, nil
}

func (c *RedisSnapshotCache) Get(ctx context.Context, key string) ([]ranking.Item, bool, error) {
	if err := checkRedisKey(key); err != nil {
		return nil, false, err
	}
	var items []ranking.Item
	var hit bool
	err := c.exchange(ctx, []string{"GET", key}, func(r *bufio.Reader) error {
		var err error
		items, hit, err = readRedisSnapshot(r)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return items, hit, nil
}

func (c *RedisSnapshotCache) Put(ctx context.Context, key string, items []ranking.Item, ttl time.Duration) error {
	if err := checkRedisKey(key); err != nil {
		return err
	}
	if ttl < time.Millisecond || ttl > 5*time.Minute {
		return errors.New("invalid Redis snapshot TTL")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := encodeSnapshot(items)
	if err != nil {
		return err
	}
	return c.exchange(ctx, []string{"SET", key, string(payload), "PX", strconv.FormatInt(ttl.Milliseconds(), 10)}, func(r *bufio.Reader) error {
		line, err := redisLine(r)
		if err != nil || line != "+OK" {
			return errRedisReply
		}
		return nil
	})
}

func checkRedisKey(key string) error {
	if len(key) == 0 || len(key) > 256 {
		return errors.New("invalid Redis snapshot key length")
	}
	return nil
}

func (c *RedisSnapshotCache) exchange(ctx context.Context, args []string, read func(*bufio.Reader) error) (err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	w := bufio.NewWriter(conn)
	if _, err := fmt.Fprintf(w, "*%d\r\n", len(args)); err != nil {
		return err
	}
	for _, arg := range args {
		if _, err := fmt.Fprintf(w, "$%d\r\n%s\r\n", len(arg), arg); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return read(bufio.NewReader(conn))
}

// redisLine rejects oversized headers without accumulating unbounded input.
func redisLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadSlice('\n')
	if err != nil || len(line) < 2 || line[len(line)-2] != '\r' {
		return "", errRedisReply
	}
	return string(line[:len(line)-2]), nil
}

func readRedisSnapshot(r *bufio.Reader) ([]ranking.Item, bool, error) {
	line, err := redisLine(r)
	if err != nil || len(line) < 2 || line[0] != '$' {
		return nil, false, errRedisReply
	}
	if line == "$-1" {
		return nil, false, nil
	}
	n, err := strconv.ParseUint(line[1:], 10, 64)
	if err != nil {
		return nil, false, errRedisReply
	}
	if n > maxSnapshotBytes {
		return nil, false, errSnapshotSize
	}
	payload := make([]byte, int(n)+2)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, false, errRedisReply
	}
	if payload[n] != '\r' || payload[n+1] != '\n' {
		return nil, false, errRedisReply
	}
	items, err := decodeSnapshot(payload[:n])
	if err != nil {
		return nil, false, err
	}
	return items, true, nil
}
