package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"device-gateway/internal/gateway"
)

func main() {
	tcpAddr := flag.String("tcp", ":9000", "адреса TCP-слухача (наприклад, :9000)")
	udpAddr := flag.String("udp", ":9001", "адреса UDP-слухача телеметрії (наприклад, :9001)")
	webAddr := flag.String("web", ":8080", "адреса веб-консолі диспетчера (порожній рядок вимикає її)")
	flag.Parse()

	log.SetFlags(log.Ltime)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := gateway.New(gateway.Config{
		TCPAddr: *tcpAddr,
		UDPAddr: *udpAddr,
		WebAddr: *webAddr,
	})

	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "[ПОМИЛКА] Не вдалося запустити сервер: %v\n", err)
		os.Exit(1)
	}

	select {
	case <-ctx.Done():
		stop()
		log.Printf("[СЕРВЕР] Отримано сигнал завершення роботи. Запуск Graceful Shutdown...")
	case <-srv.ShutdownRequested():
		log.Printf("[СЕРВЕР] Отримано команду SHUTDOWN. Запуск Graceful Shutdown...")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)
}
