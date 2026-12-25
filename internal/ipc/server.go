package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxMessageBytes = 4 << 20
	socketMode      = 0o600
	DefaultSocket   = "/tmp/kiara-agent.sock"
)

type Handler func(ctx context.Context, conn *Conn, msg Message) error

type Server struct {
	socket  string
	handler Handler
	logger  *log.Logger

	listener net.Listener
	mu       sync.Mutex
	conns    map[*Conn]struct{}
	closed   bool
	wg       sync.WaitGroup
	nextID   uint64
}

func NewServer(socket string, handler Handler) *Server {
	return &Server{
		socket:  socket,
		handler: handler,
		logger:  log.New(os.Stderr, "ipc: ", log.LstdFlags),
		conns:   make(map[*Conn]struct{}),
	}
}

func EnsureSocketAvailable(socket string) error {
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return fmt.Errorf("create socket directory: %w", err)
	}

	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect socket: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a unix socket", socket)
	}

	conn, err := net.DialTimeout("unix", socket, 300*time.Millisecond)
	if err == nil {
		conn.Close()
		return fmt.Errorf("another agentd instance is already listening on %s", socket)
	}
	if err := os.Remove(socket); err != nil {
		return fmt.Errorf("remove stale socket: %w", err)
	}
	return nil
}

func (s *Server) Serve(ctx context.Context) error {
	listener, err := net.Listen("unix", s.socket)
	if err != nil {
		return fmt.Errorf("listen unix socket: %w", err)
	}
	if err := os.Chmod(s.socket, socketMode); err != nil {
		listener.Close()
		return fmt.Errorf("secure unix socket: %w", err)
	}

	s.mu.Lock()
	s.listener = listener
	s.mu.Unlock()
	defer s.shutdown()

	go func() {
		<-ctx.Done()
		s.shutdown()
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || s.isClosed() {
				break
			}
			if errors.Is(err, net.ErrClosed) {
				break
			}
			s.logger.Printf("accept connection: %v", err)
			continue
		}

		s.wg.Add(1)
		go s.serveConn(ctx, conn)
	}

	s.wg.Wait()
	return nil
}

func (s *Server) Broadcast(typ string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		s.logger.Printf("encode broadcast %s: %v", typ, err)
		return
	}
	msg := Message{Type: typ, Payload: raw}

	s.mu.Lock()
	conns := make([]*Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()

	for _, conn := range conns {
		if err := conn.Send(msg); err != nil {
			conn.Close()
		}
	}
}

func (s *Server) ClientCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *Server) serveConn(ctx context.Context, raw net.Conn) {
	defer s.wg.Done()

	connCtx, cancel := context.WithCancel(ctx)
	conn := newConn(raw, s.nextClientID(), cancel)

	if err := s.register(conn); err != nil {
		cancel()
		conn.Close()
		return
	}

	scanner := bufio.NewScanner(raw)
	scanner.Buffer(make([]byte, 64*1024), maxMessageBytes)

	var handlers sync.WaitGroup
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var msg Message
		if err := json.Unmarshal(line, &msg); err != nil {
			conn.ReplyError("", "invalid json frame")
			continue
		}
		if msg.Type == "" {
			conn.ReplyError(msg.ID, "missing message type")
			continue
		}
		if msg.Type == TypeResult || msg.Type == TypeError {
			continue
		}
		if msg.Type == TypeCancel {
			var request CancelRequest
			if err := json.Unmarshal(msg.Payload, &request); err != nil || strings.TrimSpace(request.RequestID) == "" {
				_ = conn.ReplyError(msg.ID, "payload cancel tidak valid")
				continue
			}
			cancelled := conn.cancelActive(strings.TrimSpace(request.RequestID))
			_ = conn.Reply(msg.ID, TypeResult, map[string]bool{"cancelled": cancelled})
			continue
		}

		requestCtx, cancelRequest := context.WithCancel(connCtx)
		conn.addActive(msg.ID, cancelRequest)
		handlers.Add(1)
		go func(request Message, ctx context.Context, cancel context.CancelFunc) {
			defer handlers.Done()
			defer conn.removeActive(request.ID)
			defer cancel()
			if err := s.handler(ctx, conn, request); err != nil {
				if ctx.Err() == nil && connCtx.Err() == nil {
					conn.ReplyError(request.ID, err.Error())
				}
			}
		}(msg, requestCtx, cancelRequest)
	}

	cancel()
	handlers.Wait()
	conn.Close()
	s.unregister(conn)

	if err := scanner.Err(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.logger.Printf("read frame: %v", err)
	}
}

func (s *Server) register(conn *Conn) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("server is shutting down")
	}
	s.conns[conn] = struct{}{}
	return nil
}

func (s *Server) unregister(conn *Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
}

func (s *Server) nextClientID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	return fmt.Sprintf("c%d", s.nextID)
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Server) shutdown() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	listener := s.listener
	conns := make([]*Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()

	if listener != nil {
		listener.Close()
	}
	for _, conn := range conns {
		conn.Close()
	}
	os.Remove(s.socket)
}

type Conn struct {
	id     string
	raw    net.Conn
	cancel context.CancelFunc

	writeMu sync.Mutex
	close   sync.Once

	activeMu sync.Mutex
	active   map[string]context.CancelFunc
}

func newConn(raw net.Conn, id string, cancel context.CancelFunc) *Conn {
	return &Conn{id: id, raw: raw, cancel: cancel, active: make(map[string]context.CancelFunc)}
}

func (c *Conn) addActive(id string, cancel context.CancelFunc) {
	if id == "" {
		return
	}
	c.activeMu.Lock()
	c.active[id] = cancel
	c.activeMu.Unlock()
}

func (c *Conn) removeActive(id string) {
	if id == "" {
		return
	}
	c.activeMu.Lock()
	delete(c.active, id)
	c.activeMu.Unlock()
}

func (c *Conn) cancelActive(id string) bool {
	c.activeMu.Lock()
	cancel, ok := c.active[id]
	c.activeMu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

func (c *Conn) ID() string {
	return c.id
}

func (c *Conn) Send(msg Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}
	data = append(data, '\n')

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.raw.Write(data); err != nil {
		return fmt.Errorf("write frame: %w", err)
	}
	return nil
}

func (c *Conn) Reply(id, typ string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode %s payload: %w", typ, err)
	}
	return c.Send(Message{ID: id, Type: typ, Payload: raw})
}

func (c *Conn) ReplyError(id, message string) error {
	return c.Send(Message{ID: id, Type: TypeError, Error: message})
}

func (c *Conn) Close() error {
	var err error
	c.close.Do(func() {
		c.cancel()
		err = c.raw.Close()
	})
	return err
}
