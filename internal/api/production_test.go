package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"golang.org/x/time/rate"
)

func TestHealthAndHeaders(t *testing.T) {
	e := newEnv(t)
	r := e.expect(e.do("GET", "/healthz", "", nil), http.StatusOK)
	if r.Header.Get("X-Content-Type-Options") != "nosniff" || r.Header.Get("X-Frame-Options") != "DENY" ||
		r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("security headers missing: %v", r.Header)
	}
	e.expect(e.do("GET", "/readyz", "", nil), http.StatusOK)
}

func TestRequestIDPropagation(t *testing.T) {
	e := newEnv(t)
	req, _ := http.NewRequest("GET", e.srv.URL+"/me", nil)
	req.Header.Set("X-Request-ID", "abc-123")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b errorBody
	if err := jsonDecode(res, &b); err != nil {
		t.Fatal(err)
	}
	if res.Header.Get("X-Request-ID") != "abc-123" || b.Error.RequestID != "abc-123" {
		t.Fatalf("request id not propagated: header=%q body=%+v", res.Header.Get("X-Request-ID"), b)
	}
	// Unsafe ids are replaced.
	req.Header.Set("X-Request-ID", "bad id <script>")
	res2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if id := res2.Header.Get("X-Request-ID"); id == "" || strings.Contains(id, " ") {
		t.Fatalf("id = %q", id)
	}
}

func TestCORS(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.CORSOrigins = []string{"http://app.test"} })
	req, _ := http.NewRequest("OPTIONS", e.srv.URL+"/tickets", nil)
	req.Header.Set("Origin", "http://app.test")
	req.Header.Set("Access-Control-Request-Method", "POST")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent || res.Header.Get("Access-Control-Allow-Origin") != "http://app.test" ||
		!strings.Contains(res.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("preflight: %d %v", res.StatusCode, res.Header)
	}
	req.Header.Set("Origin", "http://evil.test")
	res, _ = http.DefaultClient.Do(req)
	res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unknown origin allowed")
	}

	wild := httptest.NewServer(cors([]string{"*"})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})))
	defer wild.Close()
	req, _ = http.NewRequest("GET", wild.URL, nil)
	req.Header.Set("Origin", "http://any.test")
	res, _ = http.DefaultClient.Do(req)
	res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("wildcard origin")
	}
}

func TestRateLimits(t *testing.T) {
	e := newEnv(t, func(o *Options) {
		o.RateLimitRPS = 1
		o.RateLimitBurst = 3
		o.AuthPerMinute = 2
	})
	// newEnv's admin login used one of the 2 auth tokens.
	body := map[string]string{"email": "x@example.com", "password": "password123"}
	e.expect(e.do("POST", "/auth/login", "", body), http.StatusUnauthorized)
	r := e.expect(e.do("POST", "/auth/login", "", body), http.StatusTooManyRequests)
	if r.errCode(t) != "rate_limited" || r.Header.Get("Retry-After") == "" {
		t.Fatalf("429 = %s %v", r.Body, r.Header)
	}

	for i := 0; i < 3; i++ {
		e.do("GET", "/me", e.admin, nil)
	}
	e.expect(e.do("GET", "/me", e.admin, nil), http.StatusTooManyRequests)
	// Health checks are never limited.
	e.expect(e.do("GET", "/healthz", "", nil), http.StatusOK)
}

func TestRateLimiterGC(t *testing.T) {
	rl := newRateLimiter(rate.Limit(0.5), 1)
	if rl.retrySec != 3 {
		t.Fatalf("retry = %d", rl.retrySec)
	}
	rl.allow("a")
	rl.clients["a"].seen = time.Now().Add(-time.Hour)
	rl.lastGC = time.Now().Add(-2 * time.Minute)
	rl.allow("b")
	if _, ok := rl.clients["a"]; ok {
		t.Fatal("idle client not collected")
	}
}

func TestClientIP(t *testing.T) {
	s := &Server{trustProxy: true}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	if ip := s.clientIP(r); ip != "203.0.113.9" {
		t.Fatalf("ip = %s", ip)
	}
	s.trustProxy = false
	if ip := s.clientIP(r); ip != "10.0.0.1" {
		t.Fatalf("ip = %s", ip)
	}
	r.RemoteAddr = "garbage"
	if ip := s.clientIP(r); ip != "garbage" {
		t.Fatalf("ip = %s", ip)
	}
}

func TestBodyLimitsAndContentType(t *testing.T) {
	e := newEnv(t)
	big := `{"email":"` + strings.Repeat("a", maxBodyBytes) + `"}`
	r := e.expect(e.do("POST", "/auth/login", "", big), http.StatusRequestEntityTooLarge)
	if r.errCode(t) != "too_large" {
		t.Fatal(string(r.Body))
	}
	req, _ := http.NewRequest("POST", e.srv.URL+"/auth/login", bytes.NewBufferString(`email=x`))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, _ := http.DefaultClient.Do(req)
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d", res.StatusCode)
	}
}

func TestRecovererAndAccessLog(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	s := &Server{log: zap.New(core)}
	h := requestID(s.accessLog(s.recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"internal"`) {
		t.Fatalf("recover: %d %s", rec.Code, rec.Body)
	}
	if logs.FilterMessage("panic").Len() != 1 {
		t.Fatal("panic not logged")
	}
	entries := logs.FilterMessage("request").All()
	if len(entries) != 1 || entries[0].ContextMap()["status"] != int64(500) || entries[0].ContextMap()["request_id"] == "" {
		t.Fatalf("access log = %+v", entries)
	}

	// Health checks log at debug; an empty handler logs status 200.
	h = s.accessLog(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))
	last := logs.All()[logs.Len()-1]
	if last.Level != zap.DebugLevel || last.ContextMap()["status"] != int64(200) {
		t.Fatalf("health log = %+v", last)
	}
}
