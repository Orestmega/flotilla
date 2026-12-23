package agent

import (
	"fmt"
	"net"
	"strconv"
	"sync"
)

// portAllocator hands out host ports from a range. Every pod gets its own
// ports because all processes on a node share the host network.
type portAllocator struct {
	mu         sync.Mutex
	start, end int
	next       int
	used       map[int]bool
}

func newPortAllocator(start, end int) *portAllocator {
	return &portAllocator{start: start, end: end, next: start, used: map[int]bool{}}
}

func (a *portAllocator) allocate() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	size := a.end - a.start + 1
	for i := 0; i < size; i++ {
		p := a.start + (a.next-a.start+i)%size
		if a.used[p] || !portFree(p) {
			continue
		}
		a.used[p] = true
		a.next = p + 1
		if a.next > a.end {
			a.next = a.start
		}
		return p, nil
	}
	return 0, fmt.Errorf("no free ports in range %d-%d", a.start, a.end)
}

func (a *portAllocator) reserve(p int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.used[p] || !portFree(p) {
		return false
	}
	a.used[p] = true
	return true
}

func (a *portAllocator) release(p int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.used, p)
}

// portFree checks that nothing is listening on the port. It asks twice,
// because on Windows a program can listen on all addresses while another one
// has the same port on 127.0.0.1, where it would get all requests.
func portFree(p int) bool {
	for _, host := range []string{"", "127.0.0.1"} {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err != nil {
			return false
		}
		_ = ln.Close()
	}
	return true
}
