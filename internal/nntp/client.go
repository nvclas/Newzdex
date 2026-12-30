// Package nntp contains a small NNTP client for reading headers.
package nntp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const timeout = 60 * time.Second

// Config describes the access to a provider.
type Config struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLS         bool   `json:"tls"`
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	Connections int    `json:"connections"`
}

type Client struct {
	conn     net.Conn
	r        *bufio.Reader
	group    string
	overview string
	pipeline *atomic.Int32 // whether the server copes with several commands at once, shared by all connections
}

const (
	pipelineWorks = 1
	pipelineFails = 2
	pipelined     = 20 // this many questions are sent at once
)

// Patience is how long the first answers to several questions may take, until the
// server counts as one that cannot cope with this.
var Patience = 20 * time.Second

var errPipeline = errors.New("the server does not answer several commands at once")

// Dial connects and signs in.
func Dial(ctx context.Context, cfg Config) (*Client, error) {
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
	var conn net.Conn
	var err error
	if cfg.TLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: cfg.Host}}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, r: bufio.NewReaderSize(conn, 256<<10), overview: "XOVER", pipeline: new(atomic.Int32)}
	if err := c.hello(cfg); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) hello(cfg Config) error {
	c.conn.SetDeadline(time.Now().Add(timeout))
	if _, err := c.reply(200, 201); err != nil {
		return err
	}
	if cfg.Username == "" {
		return nil
	}
	line, err := c.command("AUTHINFO USER "+cfg.Username, 281, 381)
	if err == nil && strings.HasPrefix(line, "381") {
		_, err = c.command("AUTHINFO PASS "+cfg.Password, 281)
	}
	return err
}

func (c *Client) command(cmd string, expected ...int) (string, error) {
	if strings.ContainsAny(cmd, "\r\n") {
		return "", errors.New("line break in NNTP command")
	}
	if err := c.send(timeout, cmd); err != nil {
		return "", err
	}
	return c.reply(expected...)
}

func (c *Client) send(wait time.Duration, commands string) error {
	c.conn.SetDeadline(time.Now().Add(wait))
	_, err := io.WriteString(c.conn, commands+"\r\n")
	return err
}

func (c *Client) reply(expected ...int) (string, error) {
	raw, err := c.line()
	if err != nil {
		return "", err
	}
	line := strings.ToValidUTF8(string(raw), "?")
	code := 0
	if len(line) >= 3 {
		code, _ = strconv.Atoi(line[:3])
	}
	for _, want := range expected {
		if code == want {
			return line, nil
		}
	}
	return "", &textproto.Error{Code: code, Msg: strings.TrimSpace(strings.TrimPrefix(line, strconv.Itoa(code)))}
}

// line returns a line without its line break; valid until the next call.
func (c *Client) line() ([]byte, error) {
	raw, err := c.r.ReadSlice('\n')
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			return nil, errors.New("overlong line from the news server")
		}
		if errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return bytes.TrimSuffix(raw[:len(raw)-1], []byte{'\r'}), nil
}

func (c *Client) lines(each func([]byte)) error {
	for n := 0; ; n++ {
		if n%2000 == 0 {
			c.conn.SetDeadline(time.Now().Add(timeout))
		}
		line, err := c.line()
		if err != nil {
			return err
		}
		if len(line) > 0 && line[0] == '.' {
			if len(line) == 1 {
				return nil
			}
			line = line[1:]
		}
		each(line)
	}
}

// Group selects a group and returns the first and last article number.
func (c *Client) Group(name string) (first, last int64, err error) {
	line, err := c.command("GROUP "+name, 211)
	if err != nil {
		return 0, 0, err
	}
	var code int
	var count int64
	if _, err := fmt.Sscan(line, &code, &count, &first, &last); err != nil {
		return 0, 0, fmt.Errorf("unexpected answer to GROUP: %q", line)
	}
	c.group = name
	return first, last, nil
}

// Overview loads the headers of a range.
func (c *Client) Overview(group string, low, high int64) ([]Article, error) {
	if c.group != group {
		if _, _, err := c.Group(group); err != nil {
			return nil, err
		}
	}
	_, err := c.command(fmt.Sprintf("%s %d-%d", c.overview, low, high), 224)
	var status *textproto.Error
	if errors.As(err, &status) {
		switch {
		case status.Code == 420 || status.Code == 423: // the range is empty
			return nil, nil
		case (status.Code == 500 || status.Code == 501 || status.Code == 503) && c.overview == "XOVER":
			c.overview = "OVER"
			return c.Overview(group, low, high)
		}
	}
	if err != nil {
		return nil, err
	}
	articles := make([]Article, 0, high-low+1)
	dates := dateCache{}
	err = c.lines(func(line []byte) {
		if a, ok := parseOverview(line, &dates); ok {
			articles = append(articles, a)
		}
	})
	return articles, err
}

// Missing returns those of the articles that the server does not have, without
// downloading them. It sends many questions at once, because waiting for each single
// answer would take most of the time. A server that cannot cope with this is asked one
// by one from then on.
func (c *Client) Missing(messageIDs []string) (missing []string, err error) {
	size, wait := pipelined, timeout
	switch c.pipeline.Load() {
	case pipelineFails:
		size = 1
	case 0:
		wait = Patience
	}
	for some := range slices.Chunk(messageIDs, size) {
		if err := c.send(wait, "STAT <"+strings.Join(some, ">\r\nSTAT <")+">"); err != nil {
			return nil, err
		}
		for _, id := range some {
			_, err := c.reply(223)
			switch {
			case IsMissing(err):
				missing = append(missing, id)
			case err != nil && size > 1 && c.pipeline.CompareAndSwap(0, pipelineFails):
				return nil, errPipeline
			case err != nil:
				return nil, err
			}
			c.conn.SetDeadline(time.Now().Add(wait)) // some take a second for every answer
		}
		if size > 1 {
			c.pipeline.CompareAndSwap(0, pipelineWorks)
		}
	}
	return missing, nil
}

// Body loads the body of an article, lines separated by \n.
func (c *Client) Body(messageID string) ([]byte, error) {
	if _, err := c.command("BODY <"+messageID+">", 222); err != nil {
		return nil, err
	}
	body := make([]byte, 0, 800<<10)
	err := c.lines(func(line []byte) {
		body = append(append(body, line...), '\n')
	})
	return body, err
}

// IsMissing tells whether the server does not have an article (any more).
func IsMissing(err error) bool {
	var status *textproto.Error
	return errors.As(err, &status) && (status.Code == 420 || status.Code == 423 || status.Code == 430 || status.Code == 451)
}

type GroupInfo struct {
	Name     string `json:"name"`
	Articles int64  `json:"articles"`
}

// FindGroups returns the groups whose name contains text. Servers differ a lot here:
// some do not understand patterns, some only know one spelling of the command, some
// answer with an error, others with an empty list or with all groups. So names are
// compared here as well, and the commands are tried until one yields a list.
//
// If there is no list at all, unlisted says what the server answered, and the result
// is limited to well-known groups that it has.
func (c *Client) FindGroups(text string) (groups []GroupInfo, unlisted, err error) {
	var answers []string
	// Some servers want to hear MODE READER first, others do not know it
	for _, command := range []string{"LIST ACTIVE *" + strings.ToLower(text) + "*", "LIST ACTIVE", "MODE READER", "LIST"} {
		if command == "MODE READER" {
			if _, err := c.command(command, 200, 201); err != nil && !isStatus(err) {
				return []GroupInfo{}, nil, err
			}
			continue
		}
		groups, total, err := c.list(command, text)
		if len(groups) > 0 || err != nil && !refused(err) || total > 0 && len(answers) > 0 {
			return groups, nil, err
		}
		answer := fmt.Sprintf("%d groups", total)
		if err != nil {
			answer = err.Error()
		}
		answers = append(answers, command+": "+answer)
	}
	groups, err = c.ask(text)
	return groups, errors.New(strings.Join(answers, "; ")), err
}

// refused tells whether the server does not support a command, unlike a wrong
// password or a lost connection.
func refused(err error) bool {
	var status *textproto.Error
	return errors.As(err, &status) && status.Code/100 == 5 && status.Code != 502
}

func isStatus(err error) bool {
	var status *textproto.Error
	return errors.As(err, &status)
}

// list reads a list of groups and also counts all of its lines. It never returns nil
// for the groups, because that would become null in JSON.
func (c *Client) list(command, text string) (groups []GroupInfo, lines int, err error) {
	groups = []GroupInfo{}
	if _, err := c.command(command, 215); err != nil {
		return groups, 0, err
	}
	text = strings.ToLower(text)
	err = c.lines(func(line []byte) {
		lines++
		f := strings.Fields(string(line))
		if len(f) < 3 || !strings.Contains(strings.ToLower(f[0]), text) {
			return
		}
		high, _ := strconv.ParseInt(f[1], 10, 64)
		low, _ := strconv.ParseInt(f[2], 10, 64)
		groups = append(groups, GroupInfo{strings.ToValidUTF8(f[0], "?"), max(0, high-low+1)})
	})
	return groups, lines, err
}

func (c *Client) Close() {
	c.conn.SetDeadline(time.Now().Add(time.Second))
	io.WriteString(c.conn, "QUIT\r\n")
	c.conn.Close()
}
