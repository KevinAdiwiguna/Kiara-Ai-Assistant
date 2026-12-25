package ipc

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

var ErrClientClosed = errors.New("connection to agentd is closed")

type pendingCall struct {
	messages chan Message
	closed   chan struct{}
}

type Client struct {
	socket string
	conn   net.Conn

	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[string]*pendingCall
	events  func(Message)
	err     error

	done      chan struct{}
	closeOnce sync.Once
	doneOnce  sync.Once
	sequence  uint64
}

func Dial(socket string) (*Client, error) {
	conn, err := net.DialTimeout("unix", socket, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect to agentd: %w", err)
	}

	client := &Client{
		socket:  socket,
		conn:    conn,
		pending: make(map[string]*pendingCall),
		done:    make(chan struct{}),
	}
	go client.readLoop()
	return client, nil
}

func (c *Client) SetEventHandler(handler func(Message)) {
	c.mu.Lock()
	c.events = handler
	c.mu.Unlock()
}

func (c *Client) Call(ctx context.Context, typ string, payload any, onEvent func(Message)) (Message, error) {
	select {
	case <-c.done:
		return Message{}, c.failure()
	default:
	}

	id, err := c.nextRequestID()
	if err != nil {
		return Message{}, err
	}

	envelope := Message{ID: id, Type: typ}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return Message{}, fmt.Errorf("encode %s payload: %w", typ, err)
		}
		envelope.Payload = raw
	}

	call := &pendingCall{
		messages: make(chan Message, 64),
		closed:   make(chan struct{}),
	}
	c.mu.Lock()
	c.pending[id] = call
	c.mu.Unlock()
	defer func() {
		c.unregister(id)
		close(call.closed)
	}()

	data, err := json.Marshal(envelope)
	if err != nil {
		return Message{}, fmt.Errorf("encode request: %w", err)
	}
	data = append(data, '\n')

	c.writeMu.Lock()
	_, writeErr := c.conn.Write(data)
	c.writeMu.Unlock()
	if writeErr != nil {
		return Message{}, fmt.Errorf("send request: %w", writeErr)
	}

	for {
		select {
		case msg := <-call.messages:
			switch msg.Type {
			case TypeResult:
				return msg, nil
			case TypeError:
				if msg.Error == "" {
					return msg, errors.New("request failed")
				}
				return msg, errors.New(msg.Error)
			default:
				if onEvent != nil {
					onEvent(msg)
				}
			}
		case <-ctx.Done():
			c.sendCancel(id)
			return Message{}, ctx.Err()
		case <-c.done:
			return Message{}, c.failure()
		}
	}
}

func (c *Client) sendCancel(targetID string) {
	id, err := c.nextRequestID()
	if err != nil {
		return
	}
	payload, err := json.Marshal(CancelRequest{RequestID: targetID})
	if err != nil {
		return
	}
	data, err := json.Marshal(Message{ID: id, Type: TypeCancel, Payload: payload})
	if err != nil {
		return
	}
	data = append(data, '\n')
	c.writeMu.Lock()
	_, _ = c.conn.Write(data)
	c.writeMu.Unlock()
}

func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.conn.Close()
	})
	c.setFailure(ErrClientClosed)
	return err
}

func (c *Client) readLoop() {
	defer func() {
		if recovered := recover(); recovered != nil {
			c.setFailure(fmt.Errorf("read loop panic: %v", recovered))
		}
	}()

	scanner := bufio.NewScanner(c.conn)
	scanner.Buffer(make([]byte, 64*1024), maxMessageBytes)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg Message
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		c.dispatch(msg)
	}

	if err := scanner.Err(); err != nil {
		c.setFailure(fmt.Errorf("read from agentd: %w", err))
		return
	}
	c.setFailure(ErrClientClosed)
}

func (c *Client) dispatch(msg Message) {
	if msg.ID == "" {
		c.mu.Lock()
		handler := c.events
		c.mu.Unlock()
		if handler != nil {
			handler(msg)
		}
		return
	}

	c.mu.Lock()
	call, ok := c.pending[msg.ID]
	c.mu.Unlock()
	if !ok {
		return
	}
	select {
	case call.messages <- msg:
	case <-call.closed:
	case <-c.done:
	}
}

func (c *Client) unregister(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Client) nextRequestID() (string, error) {
	buffer := make([]byte, 4)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate request id: %w", err)
	}
	c.mu.Lock()
	c.sequence++
	sequence := c.sequence
	c.mu.Unlock()
	return fmt.Sprintf("%d-%d-%s", sequence, time.Now().UnixNano(), hex.EncodeToString(buffer)), nil
}

func (c *Client) setFailure(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()

	c.doneOnce.Do(func() {
		close(c.done)
	})
}

func (c *Client) failure() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	return ErrClientClosed
}
