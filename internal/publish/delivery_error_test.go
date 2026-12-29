package publish

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
)

// The error of a delivery holds nothing of what a receiver answers, which may
// repeat the path and query of the request.
func TestDeliveryErrorRepeatsNothingOfTheAnswer(t *testing.T) {
	for name, answer := range map[string]string{
		"unparsable Location": "HTTP/1.1 302 Found\r\nLocation: https://hooks.example.com:x%s\r\nContent-Length: 0\r\n\r\n",
		"status code":         "HTTP/1.1 %s\r\n\r\n",
		"header":              "HTTP/1.1 200 OK\r\nPOST %s HTTP/1.1\r\n\r\n",
		"first line":          "POST %s HTTP/1.1\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				req, err := http.ReadRequest(bufio.NewReader(conn))
				if err != nil {
					return
				}
				_, _ = fmt.Fprintf(conn, answer, req.URL.RequestURI())
			}()
			origin := "http://" + l.Addr().String()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+"/made-up-path?key=made-up-query", nil)
			if err != nil {
				t.Fatal(err)
			}
			client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("the answer was read")
			}
			if !strings.Contains(err.Error(), "made-up-query") {
				t.Fatalf("Go's error does not repeat the request: %v", err)
			}
			want := fmt.Sprintf("Post %q: the endpoint's answer cannot be read", origin)
			if got := deliveryError(err); got != want {
				t.Errorf("%s, want %s", got, want)
			}
		})
	}
}

// Why an address cannot be parsed quotes pieces of it.
func TestDeliveryErrorOfAnUnparsableAddress(t *testing.T) {
	_, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://hooks.example.com:made-up-port/made-up-path", nil)
	if err == nil {
		t.Fatal("parsed")
	}
	if got := deliveryError(err); strings.Contains(got, "made-up") {
		t.Error(got)
	}
}
