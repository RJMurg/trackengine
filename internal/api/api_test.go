package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"git.rjm.ie/rjmurg/trackengine/internal/irishrail"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../irishrail/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func empty(root string) []byte {
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="utf-8"?><%s xmlns="http://api.irishrail.ie/realtime/" />`, root)
}

// fakeUpstream serves fixtures in place of the Irish Rail API
type fakeUpstream struct {
	t       *testing.T
	down    atomic.Bool
	garbage atomic.Bool
	mu      sync.Mutex
	calls   []*url.URL
}

func (u *fakeUpstream) last() *url.URL {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls[len(u.calls)-1]
}

func (u *fakeUpstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.calls)
}

func (u *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	u.calls = append(u.calls, r.URL)
	u.mu.Unlock()

	if u.down.Load() {
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return
	}
	if u.garbage.Load() {
		w.Write([]byte("<html><body>Sorry, we're down<br></body></html>"))
		return
	}

	params := r.URL.Query()
	var body []byte
	switch r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:] {
	case "getAllStationsXML_WithStationType":
		// Pretend every station is mainline and nothing else exists
		body = empty("ArrayOfObjStation")
		if slices.Contains([]string{"A", "M"}, params.Get("StationType")) {
			body = fixture(u.t, "stations.xml")
		}
	case "getCurrentTrainsXML_WithTrainType":
		body = fixture(u.t, "trains.xml")
	case "getStationsFilterXML":
		body = empty("ArrayOfObjStationFilter")
		if params.Get("StationText") == "bray" {
			body = fixture(u.t, "filter.xml")
		}
	case "getStationDataByCodeXML_WithNumMins":
		body = empty("ArrayOfObjStationData")
		if params.Get("StationCode") == "CNLLY" {
			body = fixture(u.t, "station.xml")
		}
	case "getTrainMovementsXML":
		body = empty("ArrayOfObjTrainMovements")
		if params.Get("TrainId") == "A215" && params.Get("TrainDate") == "28 Oct 2026" {
			body = fixture(u.t, "movements-complete.xml")
		}
	default:
		http.NotFound(w, r)
		return
	}
	w.Write(body)
}

type testServer struct {
	upstream *fakeUpstream
	url      string
}

func start(t *testing.T, rateLimit int) *testServer {
	t.Helper()
	return startWith(t, Options{RateLimitPerMinute: rateLimit})
}

func startWith(t *testing.T, options Options) *testServer {
	t.Helper()

	fake := &fakeUpstream{t: t}
	upstream := httptest.NewServer(fake)
	t.Cleanup(upstream.Close)

	options.Client = irishrail.New(irishrail.Options{BaseURL: upstream.URL + "/"})
	server := httptest.NewServer(New(options))
	t.Cleanup(server.Close)

	return &testServer{fake, server.URL}
}

type response struct {
	status  int
	headers http.Header
	raw     string
	body    map[string]any
}

func (s *testServer) request(t *testing.T, method, path string) response {
	t.Helper()

	req, err := http.NewRequest(method, s.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}

	result := response{status: res.StatusCode, headers: res.Header, raw: string(raw)}
	json.Unmarshal(raw, &result.body)
	return result
}

func (s *testServer) get(t *testing.T, path string) response {
	t.Helper()
	return s.request(t, http.MethodGet, path)
}

// Every response below was captured from the TypeScript version, which this
// replaced. Comparing bytes also pins field order, omitted fields and rounding.
func TestMatchesTypeScriptResponses(t *testing.T) {
	data, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}

	var cases []struct {
		Path   string `json:"path"`
		Status int    `json:"status"`
		Body   string `json:"body"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}

	server := start(t, 0)
	for _, want := range cases {
		t.Run(want.Path, func(t *testing.T) {
			got := server.get(t, want.Path)
			if got.status != want.Status {
				t.Errorf("status: got %d, want %d", got.status, want.Status)
			}
			if got.raw != want.Body {
				t.Errorf("body differs\n got: %.300s\nwant: %.300s", got.raw, want.Body)
			}
			if contentType := got.headers.Get("Content-Type"); contentType != "application/json; charset=utf-8" {
				t.Errorf("content type: got %s", contentType)
			}
		})
	}
}

func TestSchemaMatchesRoutes(t *testing.T) {
	var document struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(schema, &document); err != nil {
		t.Fatal(err)
	}

	_, routes := build(Options{Client: irishrail.New(irishrail.Options{})})
	want := map[string]bool{"/healthz": true}
	for _, route := range routes {
		want[strings.TrimSuffix(route, "{$}")] = true
	}

	for path := range want {
		if _, ok := document.Paths[path]; !ok {
			t.Errorf("%s is missing from openapi.json", path)
		}
	}
	for path := range document.Paths {
		if !want[path] {
			t.Errorf("openapi.json documents %s, which doesn't exist", path)
		}
	}
}

func TestRootServesTheSchema(t *testing.T) {
	got := start(t, 0).get(t, "/")
	if got.status != http.StatusOK || got.body["openapi"] != "3.1.0" {
		t.Fatalf("got %d %.100s", got.status, got.raw)
	}
}

func TestServesUnderTheBasePath(t *testing.T) {
	server := startWith(t, Options{BasePath: "/trackengine", RateLimitPerMinute: 100})

	for _, path := range []string{"/trackengine", "/trackengine/", "/"} {
		if got := server.get(t, path); got.status != http.StatusOK || got.body["openapi"] != "3.1.0" {
			t.Errorf("%s: got %d %.100s", path, got.status, got.raw)
		}
	}

	for _, path := range []string{
		"/trackengine/stations/code/CNLLY",
		"/trackengine/stations/name/Dublin%20Connolly",
		"/trackengine/stations/filter/a%2Fb",
		"/stations/code/CNLLY",
	} {
		if got := server.get(t, path); got.status != http.StatusOK {
			t.Errorf("%s: got %d %.100s", path, got.status, got.raw)
		}
	}

	for _, path := range []string{"/trackengine/healthz", "/healthz"} {
		got := server.get(t, path)
		if got.status != http.StatusOK || got.headers.Get("RateLimit") != "" {
			t.Errorf("%s: got %d, RateLimit %q", path, got.status, got.headers.Get("RateLimit"))
		}
	}

	if got := server.get(t, "/trackengineering"); got.status != http.StatusNotFound {
		t.Errorf("got %d", got.status)
	}
}

func TestEncodesUserInputInUpstreamRequests(t *testing.T) {
	server := start(t, 0)
	server.get(t, "/stations/filter/a%26StationText%3Dbray")
	if got := server.upstream.last().Query().Get("StationText"); got != "a&stationtext=bray" {
		t.Fatalf("got %s", got)
	}
}

func TestPassesParametersUpstream(t *testing.T) {
	server := start(t, 0)

	server.get(t, "/stations/code/cnlly/30")
	if got := server.upstream.last().Query().Get("NumMins"); got != "30" {
		t.Errorf("NumMins: got %s", got)
	}

	server.get(t, "/trains/type/dart")
	if got := server.upstream.last().Query().Get("TrainType"); got != "D" {
		t.Errorf("TrainType: got %s", got)
	}
}

func TestReportsUpstreamStatus(t *testing.T) {
	server := start(t, 0)

	ok := server.get(t, "/other/status")
	if ok.status != http.StatusOK || ok.body["upstream"] != "ok" {
		t.Fatalf("got %d %s", ok.status, ok.raw)
	}

	server.upstream.down.Store(true)
	down := server.get(t, "/other/status")
	if down.status != http.StatusServiceUnavailable || down.body["upstream"] != "down" {
		t.Fatalf("got %d %s", down.status, down.raw)
	}
}

func TestCachesUpstreamResponses(t *testing.T) {
	server := start(t, 0)
	server.get(t, "/stations")

	calls := server.upstream.count()
	server.get(t, "/stations")
	if got := server.upstream.count(); got != calls {
		t.Fatalf("got %d calls, want %d", got, calls)
	}
}

func TestReportsUpstreamFailuresAndKeepsServing(t *testing.T) {
	server := start(t, 0)

	server.upstream.down.Store(true)
	got := server.get(t, "/stations/filter/uncached")
	if got.status != http.StatusBadGateway || !strings.Contains(got.raw, "503") {
		t.Fatalf("got %d %s", got.status, got.raw)
	}

	server.upstream.down.Store(false)
	if got := server.get(t, "/stations/filter/uncached"); got.status != http.StatusOK {
		t.Fatalf("got %d", got.status)
	}
}

func TestInvalidUpstreamBodiesAre502AndNotCached(t *testing.T) {
	server := start(t, 0)

	server.upstream.garbage.Store(true)
	for _, path := range []string{"/trains", "/trains/history/A215/28-10-2026", "/stations/filter/bray"} {
		if got := server.get(t, path); got.status != http.StatusBadGateway {
			t.Errorf("%s: got %d %s", path, got.status, got.raw)
		}
	}

	server.upstream.garbage.Store(false)
	if got := server.get(t, "/trains"); got.status != http.StatusOK {
		t.Fatalf("got %d", got.status)
	}
}

func TestOnlyExactPathsAndGetMatch(t *testing.T) {
	server := start(t, 0)

	for _, path := range []string{"/STATIONS", "/stations/", "/trains/id/"} {
		if got := server.get(t, path); got.status != http.StatusNotFound || got.body["message"] != "Endpoint not found" {
			t.Errorf("%s: got %d %s", path, got.status, got.raw)
		}
	}

	if got := server.request(t, http.MethodPost, "/trains/routes"); got.status != http.StatusNotFound {
		t.Errorf("POST: got %d", got.status)
	}
}

func TestRateLimits(t *testing.T) {
	server := start(t, 2)

	var statuses []int
	var last response
	for range 3 {
		last = server.get(t, "/trains/routes")
		statuses = append(statuses, last.status)
	}
	if !slices.Equal(statuses, []int{200, 200, 429}) {
		t.Fatalf("got %v", statuses)
	}

	if last.raw != `{"message":"Too many requests","status":429}` {
		t.Errorf("got %s", last.raw)
	}
	// Exactly what express-rate-limit sent for 127.0.0.1
	if got := last.headers.Get("RateLimit-Policy"); got != `"2-in-1min"; q=2; w=60; pk=:MTJjYTE3YjQ5YWYy:` {
		t.Errorf("got %s", got)
	}
	if got := last.headers.Get("RateLimit"); got != `"2-in-1min"; r=0; t=60` {
		t.Errorf("got %s", got)
	}
	if got := last.headers.Get("Retry-After"); got != "60" {
		t.Errorf("got %s", got)
	}

	if got := server.get(t, "/healthz"); got.status != http.StatusOK {
		t.Errorf("healthz should not be rate limited, got %d", got.status)
	}
}

func TestClientIP(t *testing.T) {
	for _, test := range []struct {
		hops      int
		forwarded string
		want      string
	}{
		{0, "1.1.1.1", "9.9.9.9"},
		{1, "", "9.9.9.9"},
		{1, "1.1.1.1", "1.1.1.1"},
		{1, "6.6.6.6, 1.1.1.1", "1.1.1.1"},
		{2, "6.6.6.6, 1.1.1.1, 2.2.2.2", "1.1.1.1"},
		{5, "1.1.1.1, 2.2.2.2", "1.1.1.1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "9.9.9.9:1234"
		if test.forwarded != "" {
			r.Header.Set("X-Forwarded-For", test.forwarded)
		}
		if got := clientIP(r, test.hops); got != test.want {
			t.Errorf("%d hops of %q: got %s, want %s", test.hops, test.forwarded, got, test.want)
		}
	}
}

func TestClientKey(t *testing.T) {
	for input, want := range map[string]string{
		"1.2.3.4":               "1.2.3.4",
		"::ffff:1.2.3.4":        "1.2.3.4",
		"2001:db8:1:ff::1":      "2001:db8:1::",
		"2001:db8:1:12:3:4:5:6": "2001:db8:1::",
		"not an address":        "not an address",
	} {
		if got := clientKey(input); got != want {
			t.Errorf("%s: got %s, want %s", input, got, want)
		}
	}
}
