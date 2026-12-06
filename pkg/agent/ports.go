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

// portFree checks that nothing is listening on the port.
func portFree(p int) bool {
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(p))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}
