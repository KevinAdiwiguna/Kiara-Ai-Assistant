package minecraft

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

const (
	packetResponse = 0
	packetAuth     = 3
	packetCommand  = 2
	maxPacketBytes = 1 << 20
)

type Client struct {
	Address  string
	Password string
	Timeout  time.Duration
}

func NewClient(address, password string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{Address: strings.TrimSpace(address), Password: password, Timeout: timeout}
}

func (c *Client) Command(ctx context.Context, command string) (string, error) {
	if c == nil || strings.TrimSpace(c.Address) == "" {
		return "", errors.New("RCON Minecraft belum dikonfigurasi")
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return "", errors.New("perintah RCON kosong")
	}
	dialer := net.Dialer{Timeout: c.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return "", fmt.Errorf("hubungkan RCON %s: %w", c.Address, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(c.Timeout)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	_ = conn.SetDeadline(deadline)

	authID := int32(1)
	if err := writePacket(conn, authID, packetAuth, c.Password); err != nil {
		return "", fmt.Errorf("kirim autentikasi RCON: %w", err)
	}
	if _, err := readPacketWithID(conn, authID); err != nil {
		return "", fmt.Errorf("autentikasi RCON gagal: %w", err)
	}
	commandID := int32(2)
	if err := writePacket(conn, commandID, packetCommand, command); err != nil {
		return "", fmt.Errorf("kirim perintah RCON: %w", err)
	}
	var output strings.Builder
	for {
		id, body, err := readPacket(conn)
		if err != nil {
			if output.Len() > 0 && (errors.Is(err, io.EOF) || isTimeout(err)) {
				break
			}
			return "", fmt.Errorf("baca respons RCON: %w", err)
		}
		if id == commandID || id == -1 {
			output.WriteString(body)
			// Respons panjang dikirim dalam beberapa paket; tunggu paket lanjutan singkat.
			_ = conn.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
			continue
		}
		if output.Len() > 0 {
			break
		}
	}
	return strings.TrimSpace(output.String()), nil
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func writePacket(writer io.Writer, id int32, packetType int32, body string) error {
	payload := make([]byte, 0, 10+len(body)+2)
	payload = binary.LittleEndian.AppendUint32(payload, uint32(id))
	payload = binary.LittleEndian.AppendUint32(payload, uint32(packetType))
	payload = append(payload, []byte(body)...)
	payload = append(payload, 0, 0)
	header := make([]byte, 4)
	binary.LittleEndian.PutUint32(header, uint32(len(payload)))
	if _, err := writer.Write(header); err != nil {
		return err
	}
	_, err := writer.Write(payload)
	return err
}

func readPacket(reader io.Reader) (int32, string, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(reader, header); err != nil {
		return 0, "", err
	}
	size := int(binary.LittleEndian.Uint32(header))
	if size < 10 || size > maxPacketBytes {
		return 0, "", fmt.Errorf("ukuran paket RCON tidak valid: %d", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return 0, "", err
	}
	id := int32(binary.LittleEndian.Uint32(payload[0:4]))
	body := payload[8:]
	if index := bytes.IndexByte(body, 0); index >= 0 {
		body = body[:index]
	}
	return id, string(body), nil
}

func readPacketWithID(reader io.Reader, expected int32) (int32, error) {
	id, _, err := readPacket(reader)
	if err != nil {
		return 0, err
	}
	if id == -1 {
		return 0, errors.New("password RCON ditolak")
	}
	if id != expected {
		return 0, fmt.Errorf("id paket RCON tidak cocok: %d != %d", id, expected)
	}
	return id, nil
}
