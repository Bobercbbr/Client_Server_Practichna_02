package gateway

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func startTestServer(t *testing.T) *Server {
	t.Helper()
	srv := New(Config{TCPAddr: "127.0.0.1:0", UDPAddr: "127.0.0.1:0", WebAddr: ""})
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	})
	return srv
}

func dialTest(t *testing.T, srv *Server) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", srv.TCPAddr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, bufio.NewReader(conn)
}

func readWithTimeout(t *testing.T, conn net.Conn, r *bufio.Reader) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return strings.TrimSpace(line)
}

func sendLine(t *testing.T, conn net.Conn, line string) {
	t.Helper()
	if _, err := fmt.Fprintf(conn, "%s\n", line); err != nil {
		t.Fatalf("write %q: %v", line, err)
	}
}

func TestCommands(t *testing.T) {
	srv := startTestServer(t)
	conn, r := dialTest(t, srv)

	if got := readWithTimeout(t, conn, r); !strings.Contains(got, "Ласкаво просимо") {
		t.Fatalf("welcome: got %q", got)
	}

	sendLine(t, conn, "ECHO Тестова перевірка")
	if got := readWithTimeout(t, conn, r); got != "[ECHO]: Тестова перевірка" {
		t.Fatalf("ECHO: got %q", got)
	}

	sendLine(t, conn, "TIME")
	got := readWithTimeout(t, conn, r)
	if !strings.HasPrefix(got, "[TIME]: ") {
		t.Fatalf("TIME: got %q", got)
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimPrefix(got, "[TIME]: ")); err != nil {
		t.Fatalf("TIME format: %v", err)
	}

	sendLine(t, conn, "NOPE")
	if got := readWithTimeout(t, conn, r); !strings.Contains(got, "Невідома команда") {
		t.Fatalf("unknown command: got %q", got)
	}

	sendLine(t, conn, "CLOSE")
	got = readWithTimeout(t, conn, r)
	if !strings.Contains(got, "До побачення") {
		t.Fatalf("CLOSE: got %q", got)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := r.ReadString('\n'); err == nil {
		t.Fatal("connection should be closed after CLOSE")
	}
}

func TestBroadcastAndPresence(t *testing.T) {
	srv := startTestServer(t)

	c1, r1 := dialTest(t, srv)
	readWithTimeout(t, c1, r1) // welcome

	c2, r2 := dialTest(t, srv)
	readWithTimeout(t, c2, r2) // welcome c2

	join := readWithTimeout(t, c1, r1)
	if !strings.Contains(join, "Підключився новий клієнт") {
		t.Fatalf("join notice: got %q", join)
	}

	sendLine(t, c1, "BROADCAST Усім привіт у диспетчерській!")
	ack := readWithTimeout(t, c1, r1)
	if !strings.Contains(ack, "надіслано 1 клієнтам") {
		t.Fatalf("sender ack: got %q", ack)
	}

	msg := readWithTimeout(t, c2, r2)
	if !strings.Contains(msg, "[СПОВІЩАННЯ від ") || !strings.Contains(msg, "Усім привіт") {
		t.Fatalf("broadcast delivery: got %q", msg)
	}

	c2.Close()
	left := readWithTimeout(t, c1, r1)
	if !strings.Contains(left, "Клієнт відключився") {
		t.Fatalf("leave notice: got %q", left)
	}
}

func TestTelemetryBroadcast(t *testing.T) {
	srv := startTestServer(t)
	conn, r := dialTest(t, srv)
	readWithTimeout(t, conn, r)

	_, port, err := net.SplitHostPort(srv.UDPAddr().String())
	if err != nil {
		t.Fatalf("udp addr: %v", err)
	}
	udp, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatalf("udp dial: %v", err)
	}
	defer udp.Close()

	if _, err := udp.Write([]byte("temp=24.5;press=750")); err != nil {
		t.Fatalf("udp write: %v", err)
	}

	got := readWithTimeout(t, conn, r)
	if !strings.Contains(got, "[TELEMETRY from ") || !strings.Contains(got, "temp=24.5;press=750") {
		t.Fatalf("telemetry: got %q", got)
	}
}

func TestGracefulShutdown(t *testing.T) {
	srv := startTestServer(t)
	conn, r := dialTest(t, srv)
	readWithTimeout(t, conn, r)

	sendLine(t, conn, "SHUTDOWN")
	initiated := readWithTimeout(t, conn, r)
	if !strings.Contains(initiated, "Ініційовано") {
		t.Fatalf("shutdown ack: got %q", initiated)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		srv.Shutdown(ctx)
		close(done)
	}()

	select {
	case <-srv.ShutdownRequested():
	case <-time.After(2 * time.Second):
		t.Fatal("ShutdownRequested was not closed")
	}

	final := readWithTimeout(t, conn, r)
	if !strings.Contains(final, "SERVER_SHUTTING_DOWN") {
		t.Fatalf("final notice: got %q", final)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown did not complete")
	}
}

func TestBroadcastFromManyClients(t *testing.T) {
	srv := startTestServer(t)

	const n = 8
	conns := make([]net.Conn, n)
	readers := make([]*bufio.Reader, n)
	for i := 0; i < n; i++ {
		conns[i], readers[i] = dialTest(t, srv)
		readWithTimeout(t, conns[i], readers[i])
	}

	// Кожному клієнту доведеться прочитати n-1 сповіщень про приєднання,
	// перш ніж дійти до власне широкомовного повідомлення.
	for i := 1; i < n; i++ {
		for j := 0; j < i; j++ {
			readWithTimeout(t, conns[j], readers[j])
		}
	}

	sendLine(t, conns[0], "BROADCAST stress")
	for i := 1; i < n; i++ {
		line := readWithTimeout(t, conns[i], readers[i])
		if !strings.Contains(line, "stress") {
			t.Fatalf("client %d: got %q", i, line)
		}
	}
}
