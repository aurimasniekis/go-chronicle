package main

import "testing"

func TestHealthURL(t *testing.T) {
	for _, tt := range []struct{ listen, mgmt, want string }{
		{"", "", "http://127.0.0.1:8090/readyz"},
		{"0.0.0.0:8091", "", "http://127.0.0.1:8091/readyz"},
		{"0.0.0.0:8091", "0.0.0.0:9090", "http://127.0.0.1:9090/readyz"},
		{"", ":9090", "http://127.0.0.1:9090/readyz"},
		{"0.0.0.0:8091", "10.0.0.5:9090", "http://10.0.0.5:9090/readyz"},
	} {
		t.Setenv("CHRONICLE_HTTP_LISTEN", tt.listen)
		t.Setenv("CHRONICLE_HTTP_MANAGEMENT_LISTEN", tt.mgmt)
		if got := healthURL(); got != tt.want {
			t.Errorf("listen %q management %q: got %s, want %s", tt.listen, tt.mgmt, got, tt.want)
		}
	}
}
