package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSaveFailureIsVisible(t *testing.T) {
	s := newTestServer(t)
	const broken = `{"servers":"sensitive"}`
	if err := os.WriteFile(s.configPath, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/servers/test-stdio/denied-tools", "/servers/test-stdio/toggle", "/namespaces/default/set-default", "/namespaces/default/permission", "/namespaces/default/server-default"} {
		for _, hx := range []bool{false, true} {
			req := newRequest(http.MethodPost, path, strings.NewReader("server=test-stdio&tool=lookup&action=set&enabled=true"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if hx {
				req.Header.Set("HX-Request", "true")
			}
			rec := httptest.NewRecorder()
			s.httpServer.Handler.ServeHTTP(rec, req)
			if rec.Code != 500 || rec.Header().Get("X-Mcpmu-Save-Error") != "true" || rec.Header().Get("HX-Redirect") != "" ||
				!strings.Contains(rec.Body.String(), "Could not save") || strings.Contains(rec.Body.String(), "sensitive") {
				t.Errorf("path=%s hx=%t: %d %s", path, hx, rec.Code, rec.Body.String())
			}
		}
	}
	data, err := os.ReadFile(s.configPath)
	if err != nil || string(data) != broken {
		t.Fatalf("failed action replaced config: %v", err)
	}
}
