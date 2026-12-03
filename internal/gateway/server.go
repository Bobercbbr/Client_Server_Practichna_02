package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxLineLen = 8 * 1024

	welcomeText = "[СЕРВЕР] Ласкаво просимо до мережевого сервісу диспетчеризації!"

	helpText = "Доступні команди: ECHO <текст> | TIME | BROADCAST <текст> (MSG) | HELP | CLOSE | QUIT"
)

// Config містить мережеві адреси сервісу.
type Config struct {
	TCPAddr string
	UDPAddr string
	WebAddr string
}

// Server — ядро сервісу диспетчеризації та телеметрії.
//
// Один екземпляр одночасно обслуговує:
//   - TCP-клієнтів (команди та широкомовні повідомлення);
//   - UDP-датаграми телеметрії;
//   - веб-консоль диспетчера через HTTP + Server-Sent Events.
type Server struct {
	cfg Config
	log *log.Logger

	mu      sync.RWMutex
	clients map[string]*peer

	nextID atomic.Uint64

	tcpLn   net.Listener
	udpConn net.PacketConn
	httpSrv *http.Server

	wg sync.WaitGroup

	startedAt     time.Time
	shuttingDown  atomic.Bool
	shutdownReq   chan struct{}
	shutdownOnce  sync.Once
	shutdownDone  chan struct{}
	shutdownBegin atomic.Bool
}

// New створює сервер із заданою конфігурацією.
func New(cfg Config) *Server {
	if cfg.TCPAddr == "" {
		cfg.TCPAddr = ":9000"
	}
	if cfg.UDPAddr == "" {
		cfg.UDPAddr = ":9001"
	}
	return &Server{
		cfg:          cfg,
		log:          log.New(os.Stdout, "", log.Ltime),
		clients:      make(map[string]*peer),
		shutdownReq:  make(chan struct{}),
		shutdownDone: make(chan struct{}),
	}
}

// Start відкриває TCP- та UDP-слухачі, запускає веб-консоль і всі цикли
// обслуговування. Метод повертає помилку, якщо хоча б один порт зайнятий.
func (s *Server) Start() error {
	tcpLn, err := net.Listen("tcp", s.cfg.TCPAddr)
	if err != nil {
		return fmt.Errorf("не вдалося відкрити TCP-слухач %s: %w", s.cfg.TCPAddr, err)
	}

	udpConn, err := net.ListenPacket("udp", s.cfg.UDPAddr)
	if err != nil {
		tcpLn.Close()
		return fmt.Errorf("не вдалося відкрити UDP-слухач %s: %w", s.cfg.UDPAddr, err)
	}

	s.tcpLn = tcpLn
	s.udpConn = udpConn
	s.startedAt = time.Now()

	fmt.Printf("=== Мережевий сервіс диспетчеризації (TCP: %s, UDP: %s) ===\n",
		portOf(tcpLn.Addr()), portOf(udpConn.LocalAddr()))
	s.logf("[СЕРВЕР] TCP-слухач успішно відкрито на порту %s", portOf(tcpLn.Addr()))
	s.logf("[СЕРВЕР] UDP-слухач телеметрії відкрито на порту %s", portOf(udpConn.LocalAddr()))

	if s.cfg.WebAddr != "" {
		if err := s.startWeb(); err != nil {
			tcpLn.Close()
			udpConn.Close()
			return err
		}
	}

	s.wg.Add(2)
	go s.acceptLoop()
	go s.udpLoop()

	return nil
}

// TCPAddr повертає фактичну адресу TCP-слухача (корисно при порті :0).
func (s *Server) TCPAddr() net.Addr {
	if s.tcpLn == nil {
		return nil
	}
	return s.tcpLn.Addr()
}

// UDPAddr повертає фактичну адресу UDP-слухача.
func (s *Server) UDPAddr() net.Addr {
	if s.udpConn == nil {
		return nil
	}
	return s.udpConn.LocalAddr()
}

// ShutdownRequested повертає канал, який закривається після команди SHUTDOWN.
func (s *Server) ShutdownRequested() <-chan struct{} {
	return s.shutdownReq
}

func (s *Server) requestShutdown() {
	s.shutdownOnce.Do(func() {
		close(s.shutdownReq)
	})
}

func (s *Server) logf(format string, args ...any) {
	s.log.Printf(format, args...)
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()

	for {
		conn, err := s.tcpLn.Accept()
		if err != nil {
			if s.shuttingDown.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			s.logf("[ПОМИЛКА] Прийом TCP-з'єднання: %v", err)
			continue
		}

		id := s.nextID.Add(1)
		key := fmt.Sprintf("tcp:%d", id)

		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleTCP(key, conn)
		}()
	}
}

func (s *Server) handleTCP(key string, conn net.Conn) {
	remote := conn.RemoteAddr().String()

	p := newPeer(key, remote, "tcp", func(line string) error {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, err := io.WriteString(conn, line+"\r\n")
		return err
	}, func() {
		_ = conn.Close()
	})
	p.startWriter()

	s.register(p)
	defer s.unregister(p)

	reader := bufio.NewReaderSize(conn, 4096)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > maxLineLen {
			p.enqueue("[ПОМИЛКА] Рядок занадто довгий (максимум 8192 байти)")
			return
		}
		line = strings.TrimSpace(line)
		if line != "" {
			s.handleLine(p, line)
		}
		if err != nil {
			return
		}
	}
}

// register додає клієнта до реєстру, вітає його та сповіщає інших.
func (s *Server) register(p *peer) {
	s.mu.Lock()
	if old, ok := s.clients[p.key]; ok && old != p {
		old.close()
	}
	s.clients[p.key] = p
	total := len(s.clients)
	s.mu.Unlock()

	if s.shuttingDown.Load() {
		p.close()
		return
	}

	if p.kind == "web" {
		s.logf("[ПІДКЛЮЧЕННЯ] Новий веб-клієнт підключився: %s (всього: %d)", p.addr, total)
	} else {
		s.logf("[ПІДКЛЮЧЕННЯ] Новий клієнт підключився: %s (всього: %d)", p.addr, total)
	}

	p.enqueue(welcomeText)
	s.broadcastExcept(p.key, fmt.Sprintf("[СИСТЕМА] Підключився новий клієнт: %s", p.addr))
}

// unregister гарантовано видаляє клієнта з реєстру (викликається через defer).
func (s *Server) unregister(p *peer) {
	s.mu.Lock()
	if cur, ok := s.clients[p.key]; ok && cur == p {
		delete(s.clients, p.key)
	}
	s.mu.Unlock()

	p.close()

	if s.shuttingDown.Load() {
		return
	}

	s.logf("[ВІДКЛЮЧЕННЯ] Клієнт відключився: %s", p.addr)
	s.broadcastExcept(p.key, fmt.Sprintf("[СИСТЕМА] Клієнт відключився: %s", p.addr))
}

// broadcastExcept розсилає рядок усім клієнтам, крім exceptKey.
// Копія списку робиться під RLock, а самі записи — поза замком.
func (s *Server) broadcastExcept(exceptKey, line string) int {
	s.mu.RLock()
	targets := make([]*peer, 0, len(s.clients))
	for key, p := range s.clients {
		if key != exceptKey {
			targets = append(targets, p)
		}
	}
	s.mu.RUnlock()

	delivered := 0
	for _, p := range targets {
		if p.enqueue(line) {
			delivered++
		}
	}
	return delivered
}

func (s *Server) handleLine(p *peer, line string) {
	command, arg := splitCommand(line)

	switch command {
	case "ECHO":
		if arg == "" {
			p.enqueue("[ПОМИЛКА] Використання: ECHO <повідомлення>")
			return
		}
		p.enqueue("[ECHO]: " + arg)

	case "TIME":
		p.enqueue("[TIME]: " + time.Now().Format(time.RFC3339))

	case "BROADCAST", "MSG":
		if arg == "" {
			p.enqueue("[ПОМИЛКА] Використання: BROADCAST <повідомлення> (або MSG <повідомлення>)")
			return
		}
		delivered := s.broadcastExcept(p.key, fmt.Sprintf("[СПОВІЩАННЯ від %s]: %s", p.addr, arg))
		s.logf("[РОЗСИЛКА] Від %s -> %q (отримувачів: %d)", p.addr, arg, delivered)
		p.enqueue(fmt.Sprintf("[СИСТЕМА] Повідомлення надіслано %d клієнтам", delivered))

	case "HELP":
		p.enqueue("[ДОВІДКА] " + helpText)

	case "CLOSE", "QUIT":
		p.enqueue("[СЕРВЕР] До побачення! З'єднання буде закрито.")
		go func() {
			time.Sleep(150 * time.Millisecond) // дати writer-горутині дописати відповідь
			p.close()
		}()

	case "SHUTDOWN":
		s.logf("[СЕРВЕР] Команду SHUTDOWN отримано від %s", p.addr)
		p.enqueue("[СИСТЕМА] Ініційовано планове завершення роботи сервера")
		s.requestShutdown()

	default:
		p.enqueue(fmt.Sprintf("[ПОМИЛКА] Невідома команда: %s. %s", command, helpText))
	}
}

func (s *Server) udpLoop() {
	defer s.wg.Done()

	buf := make([]byte, 2048)
	for {
		n, addr, err := s.udpConn.ReadFrom(buf)
		if err != nil {
			if s.shuttingDown.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			s.logf("[ПОМИЛКА] Читання UDP-датаграми: %v", err)
			return
		}

		data := strings.TrimSpace(string(buf[:n]))
		if data == "" {
			continue
		}

		s.logf("[UDP ТЕЛЕМЕТРІЯ] Отримано %d байт від %s -> %q", n, addr, data)
		s.broadcastExcept("", fmt.Sprintf("[TELEMETRY from %s]: %s", addr, data))
	}
}

// Shutdown виконує плавне завершення: фінальне сповіщення, закриття
// слухачів і клієнтських з'єднань, очікування обслуговуючих горутин.
func (s *Server) Shutdown(ctx context.Context) {
	if s.shutdownBegin.CompareAndSwap(false, true) {
		s.performShutdown(ctx)
		close(s.shutdownDone)
	}

	select {
	case <-s.shutdownDone:
	case <-ctx.Done():
	}
}

func (s *Server) performShutdown(ctx context.Context) {
	s.shuttingDown.Store(true)

	s.mu.RLock()
	peers := make([]*peer, 0, len(s.clients))
	for _, p := range s.clients {
		peers = append(peers, p)
	}
	s.mu.RUnlock()

	for _, p := range peers {
		p.enqueue("[СИСТЕМА]: SERVER_SHUTTING_DOWN")
	}
	if len(peers) > 0 {
		// Даємо writer-горутинам час дописати фінальне сповіщення.
		time.Sleep(150 * time.Millisecond)
	}

	if s.tcpLn != nil {
		_ = s.tcpLn.Close()
	}
	if s.udpConn != nil {
		_ = s.udpConn.Close()
	}

	s.mu.Lock()
	for _, p := range s.clients {
		p.close()
	}
	s.clients = make(map[string]*peer)
	s.mu.Unlock()

	if s.httpSrv != nil {
		webCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.httpSrv.Shutdown(webCtx)
		cancel()
	}

	waitDone := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(waitDone)
	}()

	select {
	case <-waitDone:
	case <-ctx.Done():
	}

	s.logf("[СЕРВЕР] Сповіщено активних клієнтів: %d. З'єднання безпечно закриті.", len(peers))
	s.logf("[СЕРВЕР] Роботу сервера успішно завершено.")
}

// splitCommand розділяє рядок протоколу на команду та аргумент.
func splitCommand(line string) (string, string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", ""
	}
	parts := strings.SplitN(line, " ", 2)
	command := strings.ToUpper(strings.TrimSpace(parts[0]))
	arg := ""
	if len(parts) == 2 {
		arg = strings.TrimSpace(parts[1])
	}
	return command, arg
}

func portOf(addr net.Addr) string {
	if addr == nil {
		return "?"
	}
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return port
}
