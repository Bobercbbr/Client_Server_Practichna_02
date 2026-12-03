// Command sensor — емулятор IoT-датчика, який надсилає UDP-телеметрію
// на сервер диспетчеризації.
//
// Приклад:
//
//	go run ./cmd/sensor -msg "temp=24.5;press=750"
//	go run ./cmd/sensor -count 5 -interval 1s -msg "vibration=0.12;rpm=1450"
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:9001", "адреса UDP-сервера телеметрії")
	msg := flag.String("msg", "temp=24.5;press=750", "текст датаграми")
	count := flag.Int("count", 1, "кількість датаграм")
	interval := flag.Duration("interval", time.Second, "інтервал між датаграмами")
	flag.Parse()

	conn, err := net.Dial("udp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[СЕНСОР] Не вдалося створити UDP-сокет: %v\n", err)
		os.Exit(1)
	}
	defer conn.Close()

	for i := 1; i <= *count; i++ {
		payload := fmt.Sprintf("%s", *msg)
		if *count > 1 {
			payload = fmt.Sprintf("%s;seq=%d", *msg, i)
		}
		if _, err := conn.Write([]byte(payload)); err != nil {
			fmt.Fprintf(os.Stderr, "[СЕНСОР] Помилка надсилання: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("[СЕНСОР] Надіслано %d байт на %s -> %q\n", len(payload), *addr, payload)
		if i < *count {
			time.Sleep(*interval)
		}
	}
}
