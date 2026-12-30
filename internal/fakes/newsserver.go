// Package fakes simulates other systems for tests and for trying things out.
package fakes

import (
	"bufio"
	"fmt"
	"net"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NewsServer is a small NNTP server that keeps its posts in memory.
type NewsServer struct {
	User, Password string
	OnlyOver       bool          // only knows OVER, not the older XOVER
	List           string        // how LIST is answered: "" properly, "empty" or "refused" with a pattern, "all" ignores patterns, "active" knows only LIST ACTIVE, "reader" after MODE READER, "none" always empty, "off" refused
	DropAfter      int           // cuts the n-th request off in the middle of the answer
	Refuse         string        // range that the server answers with an error
	Behind         int64         // posts from this number on are only mentioned by GROUP, a request does not find them yet
	Forgetful      bool          // only hears the first of several commands that arrive together
	Boastful       bool          // claims to have every article
	MaxConnections int           // it refuses connections beyond this, 0 = unlimited
	Delay          time.Duration // every request takes this long

	mu       sync.Mutex
	listener net.Listener
	groups   map[string]map[int64]string // group -> number -> overview line
	bodies   map[string][]byte           // message ID -> body
	requests int
	fetched  []string
	open     int
	peak     int
}

func NewNewsServer(address string) (*NewsServer, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	s := &NewsServer{User: "user", Password: "secret", listener: listener, groups: map[string]map[int64]string{},
		bodies: map[string][]byte{}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s, nil
}

func (s *NewsServer) Close() { s.listener.Close() }

func (s *NewsServer) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

// Post is a post. If Number is 0, it gets the next free number.
type Post struct {
	Number    int64
	Subject   string
	Poster    string
	Age       time.Duration
	MessageID string
	Size      int
	Body      []byte // body, lines separated by \r\n
	Gone      bool   // the header is there, the article is gone
}

func (s *NewsServer) Add(group string, posts ...Post) {
	s.mu.Lock()
	defer s.mu.Unlock()
	articles := s.groups[group]
	if articles == nil {
		articles = map[int64]string{}
		s.groups[group] = articles
	}
	_, last := bounds(articles)
	for _, p := range posts {
		if p.Number == 0 {
			p.Number = last + 1
		}
		last = max(last, p.Number)
		if p.Poster == "" {
			p.Poster = "Demo <demo@example.org>"
		}
		if p.MessageID == "" {
			p.MessageID = fmt.Sprintf("%s.%d@example.org", group, p.Number)
		}
		if p.Size == 0 {
			p.Size = 750_000
		}
		if !p.Gone {
			s.bodies[p.MessageID] = p.Body
		}
		articles[p.Number] = fmt.Sprintf("%d\t%s\t%s\t%s\t<%s>\t\t%d\t6000", p.Number, p.Subject, p.Poster,
			time.Now().Add(-p.Age).Format(time.RFC1123Z), p.MessageID, p.Size)
	}
}

// Clear empties a group as if the server had renumbered it.
func (s *NewsServer) Clear(group string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups[group] = map[int64]string{}
}

// Remove withdraws single posts.
func (s *NewsServer) Remove(group string, numbers ...int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, number := range numbers {
		delete(s.groups[group], number)
	}
}

// Fetched returns the ranges requested since the last call.
func (s *NewsServer) Fetched() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.fetched
	s.fetched = nil
	return list
}

// Peak returns how many connections were open at once, at most, since the last call.
func (s *NewsServer) Peak() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	peak := s.peak
	s.peak = s.open
	return peak
}

func bounds(articles map[int64]string) (first, last int64) {
	for number := range articles {
		if first == 0 || number < first {
			first = number
		}
		last = max(last, number)
	}
	return first, last
}

func (s *NewsServer) serve(conn net.Conn) {
	defer conn.Close()
	s.mu.Lock()
	s.open++
	refused := s.MaxConnections > 0 && s.open > s.MaxConnections
	if !refused {
		s.peak = max(s.peak, s.open)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.open--
		s.mu.Unlock()
	}()
	if refused {
		fmt.Fprint(conn, "502 too many connections\r\n")
		return
	}
	in, out := bufio.NewReader(conn), bufio.NewWriter(conn)
	user, signedIn, group, reader := "", false, "", false
	say := func(format string, args ...any) { fmt.Fprintf(out, format+"\r\n", args...) }
	say("200 ready")
	for out.Flush() == nil {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		if s.Forgetful {
			in.Discard(in.Buffered())
		}
		command, argument, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		switch {
		case command == "QUIT":
			say("205 bye")
			out.Flush()
			return
		case command == "AUTHINFO":
			if kind, value, _ := strings.Cut(argument, " "); kind == "USER" {
				user = value
				say("381 password?")
			} else if signedIn = user == s.User && value == s.Password; signedIn {
				say("281 welcome")
			} else {
				say("481 wrong credentials")
			}
		case !signedIn:
			say("480 authentication required")
		case command == "GROUP":
			s.mu.Lock()
			articles, ok := s.groups[argument]
			first, last := bounds(articles)
			s.mu.Unlock()
			if !ok {
				say("411 no such group")
				continue
			}
			group = argument
			say("211 %d %d %d %s", len(articles), first, last, argument)
		case command == "STAT" || command == "BODY":
			s.mu.Lock()
			body, ok := s.bodies[strings.Trim(argument, "<>")]
			s.mu.Unlock()
			if !ok && !s.Boastful {
				say("430 no such article")
				continue
			}
			if command == "STAT" {
				say("223 0 %s", argument)
				continue
			}
			say("222 0 %s", argument)
			for line := range strings.SplitSeq(string(body), "\r\n") {
				if strings.HasPrefix(line, ".") {
					line = "." + line
				}
				say("%s", line)
			}
			say(".")
		case command == "MODE" && s.List == "reader":
			reader = true
			say("200 ready")
		case command == "LIST":
			pattern := strings.TrimSpace(strings.TrimPrefix(argument, "ACTIVE"))
			if s.List == "off" || s.List == "refused" && pattern != "" || s.List == "active" && pattern == "" && argument == "" {
				say("503 not supported")
				break
			}
			say("215 list follows")
			if s.List == "none" || s.List == "reader" && !reader {
				say(".")
				break
			}
			s.mu.Lock()
			for name, articles := range s.groups {
				ok, _ := path.Match(pattern, name)
				if pattern == "" || s.List == "all" || ok && s.List != "empty" && s.List != "active" {
					first, last := bounds(articles)
					say("%s %d %d y", name, last, first)
				}
			}
			s.mu.Unlock()
			say(".")
		case command == "OVER" || command == "XOVER" && !s.OnlyOver:
			if !s.overview(group, argument, say) {
				out.Flush()
				return
			}
		default:
			say("500 unknown command")
		}
	}
}

func (s *NewsServer) overview(group, span string, say func(string, ...any)) bool {
	from, to, _ := strings.Cut(span, "-")
	low, _ := strconv.ParseInt(from, 10, 64)
	high, _ := strconv.ParseInt(to, 10, 64)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	delay := s.Delay
	s.mu.Unlock()
	time.Sleep(delay)
	s.mu.Lock()
	s.fetched = append(s.fetched, span)
	if span == s.Refuse {
		say("400 not now")
		return true
	}
	articles := s.groups[group]
	var lines []string
	for number := low; number <= high; number++ {
		if line, ok := articles[number]; ok && (s.Behind == 0 || number < s.Behind) {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		say("423 no articles in that range")
		return true
	}
	say("224 follows")
	for i, line := range lines {
		if s.requests == s.DropAfter && i == len(lines)/2 {
			return false
		}
		say("%s", line)
	}
	say(".")
	return true
}
