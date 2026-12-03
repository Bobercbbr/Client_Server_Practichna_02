package gateway

import (
	"sync"
)

// peer — уніфіковане представлення підключеного клієнта.
//
// Один і той самий тип обслуговує і TCP-клієнтів, і клієнтів веб-консолі.
// Кожен peer має власну чергу вихідних повідомлень, тому повільний клієнт
// не блокує широкомовну розсилку для всіх інших.
type peer struct {
	key  string // унікальний ключ у реєстрі сервера
	addr string // адреса для відображення в повідомленнях
	kind string // "tcp" або "web"

	send chan string
	done chan struct{}

	writeFn func(string) error // для TCP; для web дорівнює nil
	closeFn func()             // закриття мережевого з'єднання (може бути nil)

	closeOnce sync.Once
}

func newPeer(key, addr, kind string, writeFn func(string) error, closeFn func()) *peer {
	return &peer{
		key:     key,
		addr:    addr,
		kind:    kind,
		send:    make(chan string, sendQueueSize),
		done:    make(chan struct{}),
		writeFn: writeFn,
		closeFn: closeFn,
	}
}

const sendQueueSize = 64

// startWriter запускає горутину, яка послідовно вичитує чергу та пише в сокет.
// Завдяки цьому всі записи в одне з'єднання серіалізуються, а розсилка
// ніколи не виконує блокувальний Write під замком реєстру.
func (p *peer) startWriter() {
	if p.writeFn == nil {
		return
	}
	go func() {
		for {
			select {
			case line := <-p.send:
				if err := p.writeFn(line); err != nil {
					p.close()
					return
				}
			case <-p.done:
				return
			}
		}
	}()
}

// enqueue ставить повідомлення в чергу без блокування.
// Якщо клієнт не встигає читати і черга переповнена, повідомлення
// відкидається — це захищає сервер від «повільного читача».
func (p *peer) enqueue(line string) bool {
	select {
	case <-p.done:
		return false
	default:
	}

	select {
	case p.send <- line:
		return true
	case <-p.done:
		return false
	default:
		return false
	}
}

// close коректно і рівно один раз закриває клієнта.
func (p *peer) close() {
	p.closeOnce.Do(func() {
		close(p.done)
		if p.closeFn != nil {
			p.closeFn()
		}
	})
}

func (p *peer) isClosed() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}
