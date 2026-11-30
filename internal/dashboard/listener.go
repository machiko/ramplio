package dashboard

import (
	"fmt"
	"net"
	"strconv"
)

func newListener(host string, port int) (net.Listener, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dashboard: cannot bind %s: %w", addr, err)
	}
	return ln, nil
}
