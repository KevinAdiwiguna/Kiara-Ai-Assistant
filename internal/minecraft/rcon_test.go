package minecraft

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func readTestPacket(reader io.Reader) (int32, int32, string, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(reader, header); err != nil {
		return 0, 0, "", err
	}
	size := int(binary.LittleEndian.Uint32(header))
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return 0, 0, "", err
	}
	id := int32(binary.LittleEndian.Uint32(payload[0:4]))
	packetType := int32(binary.LittleEndian.Uint32(payload[4:8]))
	body := payload[8:]
	if len(body) >= 2 {
		body = body[:len(body)-2]
	}
	return id, packetType, string(body), nil
}

func TestRCONCommand(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		id, typ, body, readErr := readTestPacket(conn)
		if readErr != nil || typ != packetAuth || body != "rahasia" {
			_ = writePacket(conn, -1, packetResponse, "")
			return
		}
		_ = writePacket(conn, id, packetResponse, "")
		id, typ, body, readErr = readTestPacket(conn)
		if readErr != nil || typ != packetCommand {
			return
		}
		_ = writePacket(conn, id, packetResponse, "players: "+body)
	}()
	client := NewClient(listener.Addr().String(), "rahasia", 2*time.Second)
	output, err := client.Command(context.Background(), "list")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if output != "players: list" {
		t.Fatalf("output = %q", output)
	}
}

func TestRCONRejectsWrongPassword(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		_, _, _, _ = readTestPacket(conn)
		_ = writePacket(conn, -1, packetResponse, "")
	}()
	client := NewClient(listener.Addr().String(), "salah", 2*time.Second)
	if _, err := client.Command(context.Background(), "list"); err == nil {
		t.Fatal("expected auth error")
	}
}
