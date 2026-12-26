package code

import (
	"net"
	"time"
)

func dial(sock string, wait time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", sock, wait)
}
