package irishrail

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func upstream(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL + "/"
}

func TestTimeoutsAre504(t *testing.T) {
	client := New(Options{Timeout: 10 * time.Millisecond, BaseURL: upstream(t, func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})})

	_, err := client.Request(t.Context(), "x", nil)
	var upstreamErr *UpstreamError
	if !errors.As(err, &upstreamErr) || upstreamErr.Status != http.StatusGatewayTimeout {
		t.Fatalf("got %v", err)
	}
}

func TestLeavesOutTimingPointsOnRequest(t *testing.T) {
	body := fixture(t, "movements.xml")
	client := New(Options{BaseURL: upstream(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(body) })})

	stops, err := client.TrainMovements(t.Context(), "A215", "28 Oct 2026", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(stops) != 28 {
		t.Fatalf("got %d stops", len(stops))
	}
}

type countingTransport struct {
	trains, stations []byte
	trainCalls       atomic.Int32
	stationCalls     atomic.Int32
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body := c.stations
	if strings.Contains(r.URL.Path, "Trains") {
		c.trainCalls.Add(1)
		body = c.trains
	} else {
		c.stationCalls.Add(1)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

// Runs in a synctest bubble, so these are the real intervals in virtual time
func TestPollerPausesWhenIdleAndResumesOnDemand(t *testing.T) {
	transport := &countingTransport{trains: fixture(t, "trains.xml"), stations: fixture(t, "stations.xml")}

	synctest.Test(t, func(t *testing.T) {
		client := New(Options{Transport: transport})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			client.Run(ctx)
			close(done)
		}()

		// Startup loads all four types of both, without waiting for a request
		synctest.Wait()
		if got := transport.trainCalls.Load(); got != 4 {
			t.Fatalf("got %d train calls at startup", got)
		}
		if got := transport.stationCalls.Load(); got != 4 {
			t.Fatalf("got %d station calls at startup", got)
		}

		// Trains are polled every 20s and stations aren't, until nobody's asked for 5 minutes
		time.Sleep(10*time.Minute + time.Second)
		synctest.Wait()
		if got := transport.trainCalls.Load(); got != 4*15 {
			t.Fatalf("got %d train calls, want 15 polls before the pause", got)
		}
		if got := transport.stationCalls.Load(); got != 4 {
			t.Fatalf("got %d station calls, want none after startup", got)
		}

		// The first request after a pause wakes it and waits for fresh data
		if _, err := client.Trains(t.Context(), ServiceAll); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		resumed := transport.trainCalls.Load()
		if resumed < 4*15+1 || resumed > 4*16 {
			t.Fatalf("got %d train calls after resuming", resumed)
		}

		time.Sleep(21 * time.Second)
		synctest.Wait()
		if got := transport.trainCalls.Load(); got < resumed+4 {
			t.Fatalf("got %d train calls, want polling to have resumed from %d", got, resumed)
		}

		cancel()
		<-done
	})
}

func TestServesStaleTrainsForAMinuteWhenPollsFail(t *testing.T) {
	transport := &failableTransport{body: fixture(t, "trains.xml")}

	synctest.Test(t, func(t *testing.T) {
		client := New(Options{Transport: transport})
		if _, err := client.Trains(t.Context(), ServiceAll); err != nil {
			t.Fatal(err)
		}

		transport.down.Store(true)
		time.Sleep(79 * time.Second)
		if trains, err := client.Trains(t.Context(), ServiceAll); err != nil || len(trains) != 73 {
			t.Fatalf("got %d trains, %v", len(trains), err)
		}

		synctest.Wait()
		time.Sleep(2 * time.Second)
		_, err := client.Trains(t.Context(), ServiceAll)
		var upstreamErr *UpstreamError
		if !errors.As(err, &upstreamErr) {
			t.Fatalf("got %v, want the upstream failure", err)
		}
	})
}

type failableTransport struct {
	body []byte
	down atomic.Bool
}

func (f *failableTransport) RoundTrip(*http.Request) (*http.Response, error) {
	if f.down.Load() {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(f.body))}, nil
}
