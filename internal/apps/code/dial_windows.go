package code

import (
	"net"
	"os"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
)

// Node has no sockets in the file system here, so the file only names a pipe.
func dial(sock string, wait time.Duration) (net.Conn, error) {
	b, err := os.ReadFile(sock)
	if err != nil {
		return nil, err
	}
	return winio.DialPipe(strings.TrimSpace(string(b)), &wait)
}
