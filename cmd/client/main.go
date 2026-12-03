// Command client — консольний тестовий клієнт для протоколу
// Device & Dispatcher Gateway.
//
// Інтерактивний режим:
//
//	go run ./cmd/client -addr localhost:9000
//
// Сценарний режим (зручно для демонстрації та скриншотів):
//
//	go run ./cmd/client -script "ECHO Привіт;TIME;BROADCAST Усім привіт"
package main

import (
	"bufio"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

func main() {
	addr := flag.String("addr", "localhost:9000", "адреса TCP-сервера")
	script := flag.String("script", "", "команди через ';' для автоматичного надсилання")
	delay := flag.Duration("delay", 900*time.Millisecond, "пауза між командами сценарію")
	stay := flag.Duration("stay", 0, "скільки чекати після сценарію (0 — до закриття сервером)")
	flag.Parse()

	conn, err := net.DialTimeout("tcp", *addr, 5*time.Second)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[КЛІЄНТ] Не вдалося підключитися до %s: %v\n", *addr, err)
		os.Exit(1)
	}
	defer conn.Close()

	fmt.Printf("[КЛІЄНТ] Підключено до %s\n", *addr)

	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(conn)
		scanner.Buffer(make([]byte, 1024), 64*1024)
		for scanner.Scan() {
			fmt.Println(scanner.Text())
		}
	}()

	if *script != "" {
		for _, raw := range strings.Split(*script, ";") {
			command := strings.TrimSpace(raw)
			if command == "" {
				continue
			}
			if _, err := fmt.Fprintf(conn, "%s\n", command); err != nil {
				fmt.Fprintf(os.Stderr, "[КЛІЄНТ] Помилка надсилання: %v\n", err)
				break
			}
			time.Sleep(*delay)
		}

		if *stay > 0 {
			select {
			case <-done:
			case <-time.After(*stay):
			}
			return
		}

		<-done
		return
	}

	scanner := bufio.NewScanner(os.Stdin)
	fmt.Println("[КЛІЄНТ] Введіть команду (ECHO, TIME, BROADCAST, HELP, CLOSE) і натисніть Enter.")
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if _, err := fmt.Fprintf(conn, "%s\n", line); err != nil {
			fmt.Fprintf(os.Stderr, "[КЛІЄНТ] Помилка надсилання: %v\n", err)
			break
		}
		if strings.EqualFold(line, "CLOSE") || strings.EqualFold(line, "QUIT") {
			break
		}
	}

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
	}
}
