package behavior

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A file over 1 GB is refused from its declared length, before any of it is sent.
func TestFileTooLarge(t *testing.T) {
	readServerSources(t)
	srv := launch(t)
	host := strings.TrimPrefix(srv.base, "http://")
	c, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(c, "PUT /api/files/%s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: video/mp4\r\nContent-Length: %d\r\nExpect: 100-continue\r\nConnection: close\r\n\r\n",
		strings.Repeat("0", 64), host, srv.token("admin"), 1<<30+1)
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "PUT"})
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 413 {
		t.Fatalf("状态 %d，应为 413", res.StatusCode)
	}
}
