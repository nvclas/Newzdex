package nntp

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const attempts = 4

var (
	// Backoff is the first pause after a lost connection; it doubles each time.
	Backoff = time.Second
	// Rest is how long a connection stays unused when the server accepts no more.
	// Usually another program is using the same account at that moment.
	Rest = 10 * time.Minute
)

// Pool spreads requests over several connections and opens new ones when needed.
// Through Share every job gets a limited part of them.
type Pool struct {
	*connections
	share chan struct{}
}

type connections struct {
	cfg   Config
	slots chan struct{} // one slot per allowed connection

	pipeline atomic.Int32 // see Client.Missing

	mu      sync.Mutex
	idle    []idleClient // the one used last is at the end and is taken first
	resting int
	closed  bool
}

type idleClient struct {
	*Client
	since time.Time
}

const maxIdle = 15 * time.Second // then the connection becomes available to other programs

func NewPool(cfg Config) *Pool {
	cfg.Connections = min(max(cfg.Connections, 1), 100)
	c := &connections{cfg: cfg, slots: make(chan struct{}, cfg.Connections)}
	for range cfg.Connections {
		c.slots <- struct{}{}
	}
	return (&Pool{connections: c}).Share(0)
}

// Share returns the same pool, but with at most limit connections at once; 0 means
// all.
func (p *Pool) Share(limit int) *Pool {
	if limit <= 0 || limit > p.cfg.Connections {
		limit = p.cfg.Connections
	}
	return &Pool{p.connections, make(chan struct{}, limit)}
}

// Close waits for running requests and disconnects everything.
func (c *connections) Close() {
	c.mu.Lock()
	c.closed = true
	active := cap(c.slots) - c.resting
	c.mu.Unlock()
	for range active {
		<-c.slots
	}
	c.CloseIdle()
}

// CloseIdle disconnects at once what nobody is using.
func (c *connections) CloseIdle() { c.closeIdle(0) }

func (c *connections) closeIdle(age time.Duration) {
	c.mu.Lock()
	keep := 0
	for keep < len(c.idle) && time.Since(c.idle[len(c.idle)-1-keep].since) < age {
		keep++
	}
	old := slices.Clone(c.idle[:len(c.idle)-keep])
	c.idle = slices.Delete(c.idle, 0, len(old))
	c.mu.Unlock()
	for _, client := range old {
		client.Close()
	}
}

// take returns an existing connection or nil. The caller already has the slot.
func (c *connections) take() (client *Client) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if last := len(c.idle) - 1; last >= 0 {
		client, c.idle = c.idle[last].Client, c.idle[:last]
	}
	return client
}

func (c *connections) keep(client *Client) {
	c.mu.Lock()
	c.idle = append(c.idle, idleClient{client, time.Now()})
	c.mu.Unlock()
	c.slots <- struct{}{}
	c.closeIdle(maxIdle)
}

// release gives back a slot without a connection. If the server refuses further
// connections, the slot stays empty for a while, but at least one remains active.
func (c *connections) release(refused bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !refused || c.closed || c.resting >= cap(c.slots)-1 {
		c.slots <- struct{}{}
		return
	}
	c.resting++
	time.AfterFunc(Rest, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.resting--; !c.closed {
			c.slots <- struct{}{}
		}
	})
}

// Resting is the number of connections that currently stay unused.
func (c *connections) Resting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resting
}

// Use lends out a connection for one action. After a problem with the connection the
// action is repeated with another one. Whoever has several questions should ask them
// all in one action: getting a connection can take long while other jobs are busy.
func (p *Pool) Use(ctx context.Context, action func(*Client) error) error {
	select {
	case p.share <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-p.share }()
	for attempt := 1; ; attempt++ {
		select {
		case <-p.slots:
		case <-ctx.Done():
			return ctx.Err()
		}
		var err error
		refused := false
		c := p.take()
		if c == nil {
			c, err = Dial(ctx, p.cfg)
			if refused = tooMany(err); err == nil {
				c.pipeline = &p.pipeline
			}
		}
		if err == nil {
			if err = action(c); err == nil || IsMissing(err) {
				p.keep(c) // a missing article is not a problem of the connection
				return err
			}
			c.Close()
		}
		p.release(refused)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt == attempts || !temporary(err) {
			return err
		}
		select {
		case <-time.After(Backoff << (attempt - 1)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// tooMany recognizes that the server accepts no further connection. There is no
// common code for this, some providers report it like a wrong password.
func tooMany(err error) bool {
	var status *textproto.Error
	if !errors.As(err, &status) {
		return false
	}
	text := strings.ToLower(status.Msg)
	return status.Code == 400 || status.Code == 502 && !strings.Contains(text, "permission") ||
		status.Code/10 == 48 && strings.Contains(text, "connection")
}

func temporary(err error) bool {
	if tooMany(err) {
		return true
	}
	var status *textproto.Error
	if errors.As(err, &status) {
		// the server disconnects, or too many connections
		return status.Code == 400 || status.Code == 403 || status.Code == 502
	}
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	return !errors.As(err, &unknown) && !errors.As(err, &hostname) && !errors.As(err, &invalid)
}

func (p *Pool) Group(ctx context.Context, name string) (first, last int64, err error) {
	err = p.Use(ctx, func(c *Client) (err error) {
		first, last, err = c.Group(name)
		return err
	})
	return first, last, err
}

func (p *Pool) Overview(ctx context.Context, group string, r Range) (articles []Article, err error) {
	err = p.Use(ctx, func(c *Client) (err error) {
		articles, err = c.Overview(group, r.Low, r.High)
		return err
	})
	return articles, err
}

// Size is the number of connections this share may use at once.
func (p *Pool) Size() int { return cap(p.share) }

type Range struct{ Low, High int64 }

type Batch struct {
	Range
	Articles []Article
	Err      error
}

// Fetch loads ranges in parallel but delivers them in the given order. An error only
// concerns its own range; to stop, end ctx.
func (p *Pool) Fetch(ctx context.Context, group string, next func() (Range, bool)) <-chan Batch {
	pending := make(chan chan Batch, p.Size())
	out := make(chan Batch)
	go func() {
		defer close(pending)
		for {
			r, more := next()
			if !more {
				return
			}
			result := make(chan Batch, 1)
			select {
			case pending <- result:
			case <-ctx.Done():
				return
			}
			go func() {
				b := Batch{Range: r}
				b.Articles, b.Err = p.Overview(ctx, group, r)
				result <- b
			}()
		}
	}()
	go func() {
		defer close(out)
		for result := range pending {
			b := <-result
			select {
			case out <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// Check tests the credentials with a single connection.
func Check(ctx context.Context, cfg Config) error {
	c, err := Dial(ctx, cfg)
	if err != nil {
		return err
	}
	c.Close()
	return nil
}

// ErrNoLookup means that a server does not reveal whether it has an article.
var ErrNoLookup = errors.New("the server does not tell whether it has an article")

// CheckLookup tests the credentials and whether the server answers truthfully when
// asked for an article that cannot exist.
func CheckLookup(ctx context.Context, cfg Config) error {
	c, err := Dial(ctx, cfg)
	if err != nil {
		return err
	}
	defer c.Close()
	missing, err := c.Missing([]string{rand.Text() + "@does-not-exist.invalid"})
	var status *textproto.Error
	if errors.As(err, &status) || err == nil && len(missing) == 0 {
		return ErrNoLookup
	}
	return err
}
