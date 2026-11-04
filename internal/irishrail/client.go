// Package irishrail is a client for the Irish Rail realtime API
// (http://api.irishrail.ie/realtime/).
package irishrail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.rjm.ie/rjmurg/trackengine/internal/cache"
)

const (
	defaultBaseURL = "https://api.irishrail.ie/realtime/realtime.asmx/"
	defaultTimeout = 10 * time.Second

	// How long each kind of response is reused before asking Irish Rail again
	ttlStations      = 6 * time.Hour
	ttlStationSearch = time.Hour
	ttlLive          = 20 * time.Second
	ttlMovements     = time.Minute

	// How long polled data outlives a failed refresh before clients see the failure
	staleLimit = time.Minute

	defaultPollInterval = 20 * time.Second
	defaultIdleAfter    = 5 * time.Minute

	maxResponseBytes = 32 << 20
	maxCacheEntries  = 500
)

// UpstreamError means the Irish Rail API failed or timed out
type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	return e.Message
}

type Options struct {
	BaseURL      string
	Timeout      time.Duration
	PollInterval time.Duration
	// How long after the last request polling pauses
	IdleAfter time.Duration
	// Replaces the default transport, for tests
	Transport http.RoundTripper
}

type Client struct {
	baseURL      string
	timeout      time.Duration
	pollInterval time.Duration
	idleAfter    time.Duration
	http         *http.Client
	cache        *cache.Cache
	lastUsed     atomic.Int64
	wake         chan struct{}
}

func New(options Options) *Client {
	c := &Client{
		baseURL:      options.BaseURL,
		timeout:      options.Timeout,
		pollInterval: options.PollInterval,
		idleAfter:    options.IdleAfter,
		http:         &http.Client{Transport: options.Transport},
		cache:        cache.New(maxCacheEntries),
		wake:         make(chan struct{}, 1),
	}
	if c.baseURL == "" {
		c.baseURL = defaultBaseURL
	}
	if c.timeout == 0 {
		c.timeout = defaultTimeout
	}
	if c.pollInterval == 0 {
		c.pollInterval = defaultPollInterval
	}
	if c.idleAfter == 0 {
		c.idleAfter = defaultIdleAfter
	}
	return c
}

// Request fetches raw XML from an endpoint, bypassing the cache
func (c *Client) Request(ctx context.Context, endpoint string, params url.Values) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}

	res, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, &UpstreamError{http.StatusBadGateway, fmt.Sprintf("Irish Rail API responded with %d", res.StatusCode)}
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return nil, transportError(err)
	}
	return body, nil
}

func transportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &UpstreamError{http.StatusGatewayTimeout, "Irish Rail API timed out"}
	}
	return &UpstreamError{http.StatusBadGateway, "Irish Rail API unreachable: " + err.Error()}
}

// query is one cacheable upstream call
type query[T any] struct {
	endpoint string
	params   url.Values
	policy   cache.Policy
	parse    func([]byte) (T, error)
}

func (q query[T]) key() string {
	return q.endpoint + "?" + q.params.Encode()
}

func (q query[T]) load(c *Client) (T, error) {
	var zero T

	body, err := c.Request(context.Background(), q.endpoint, q.params)
	if err != nil {
		return zero, err
	}

	value, err := q.parse(body)
	if err != nil {
		slog.Warn("invalid upstream response", "endpoint", q.endpoint, "error", err)
		return zero, &UpstreamError{http.StatusBadGateway, "Irish Rail API returned an invalid response"}
	}
	return value, nil
}

func fetch[T any](ctx context.Context, c *Client, q query[T]) (T, error) {
	return cache.Get(ctx, c.cache, q.key(), q.policy, func() (T, error) { return q.load(c) })
}

// refresh is called by the poller, and only goes upstream if the value would
// otherwise go out of date before the next poll
func refresh[T any](c *Client, q query[T]) {
	if !c.cache.Due(q.key(), c.pollInterval) {
		return
	}

	err := cache.Refresh(c.cache, q.key(), q.policy, func() (T, error) { return q.load(c) })
	if err != nil {
		slog.Warn("poll failed", "endpoint", q.endpoint, "error", err)
	}
}

func stationsQuery(serviceType ServiceType) query[[]Station] {
	return query[[]Station]{
		endpoint: "getAllStationsXML_WithStationType",
		params:   url.Values{"StationType": {string(serviceType)}},
		policy:   cache.Policy{TTL: ttlStations, Stale: staleLimit},
		parse:    parseStations,
	}
}

func trainsQuery(serviceType ServiceType) query[[]Train] {
	return query[[]Train]{
		endpoint: "getCurrentTrainsXML_WithTrainType",
		params:   url.Values{"TrainType": {string(serviceType)}},
		policy:   cache.Policy{TTL: ttlLive, Stale: staleLimit},
		parse:    parseTrains,
	}
}

// AllStationCodes returns every station code, including duplicate codes for the
// same station
func (c *Client) AllStationCodes(ctx context.Context, serviceType ServiceType) ([]Station, error) {
	c.touch()
	return fetch(ctx, c, stationsQuery(serviceType))
}

func (c *Client) Stations(ctx context.Context, serviceType ServiceType) ([]Station, error) {
	stations, err := c.AllStationCodes(ctx, serviceType)
	if err != nil {
		return nil, err
	}
	return DedupeStations(stations), nil
}

func (c *Client) SearchStations(ctx context.Context, search string) ([]StationSearchResult, error) {
	return fetch(ctx, c, query[[]StationSearchResult]{
		endpoint: "getStationsFilterXML",
		params:   url.Values{"StationText": {strings.ToLower(search)}},
		policy:   cache.Policy{TTL: ttlStationSearch},
		parse:    parseStationsFilter,
	})
}

func (c *Client) StationBoard(ctx context.Context, stationCode string, minutes int) (*StationBoard, error) {
	return fetch(ctx, c, query[*StationBoard]{
		endpoint: "getStationDataByCodeXML_WithNumMins",
		params:   url.Values{"StationCode": {stationCode}, "NumMins": {strconv.Itoa(minutes)}},
		policy:   cache.Policy{TTL: ttlLive},
		parse:    parseStationBoard,
	})
}

func (c *Client) Trains(ctx context.Context, serviceType ServiceType) ([]Train, error) {
	c.touch()
	return fetch(ctx, c, trainsQuery(serviceType))
}

// TrainMovements returns nil for an unknown train. date is in the upstream
// format, "DD Mon YYYY".
func (c *Client) TrainMovements(ctx context.Context, trainID, date string, includeTimingPoints bool) ([]TrainStop, error) {
	stops, err := fetch(ctx, c, query[[]TrainStop]{
		endpoint: "getTrainMovementsXML",
		params:   url.Values{"TrainId": {trainID}, "TrainDate": {date}},
		policy:   cache.Policy{TTL: ttlMovements},
		parse:    parseTrainMovements,
	})
	if err != nil || includeTimingPoints || stops == nil {
		return stops, err
	}

	filtered := make([]TrainStop, 0, len(stops))
	for _, stop := range stops {
		if stop.LocationType != LocationTimingPoint {
			filtered = append(filtered, stop)
		}
	}
	return filtered, nil
}

// POLLING

// touch records that polled data was wanted, waking the poller if it's paused.
// It's called from the polled methods rather than for every request, so
// /healthz and the like don't keep the poller running.
func (c *Client) touch() {
	c.lastUsed.Store(time.Now().UnixNano())
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Client) idle() bool {
	return time.Since(time.Unix(0, c.lastUsed.Load())) >= c.idleAfter
}

// Run keeps train and station data fresh until ctx is cancelled, pausing while
// nobody is asking for it. Everything else is only fetched on demand.
func (c *Client) Run(ctx context.Context) {
	c.touch()

	ticker := time.NewTicker(c.pollInterval)
	defer ticker.Stop()

	paused := false
	for {
		if c.idle() {
			if !paused {
				slog.Info("polling paused", "idleFor", c.idleAfter.String())
				paused = true
			}
			select {
			case <-ctx.Done():
				return
			case <-c.wake:
			}
			continue
		}

		if paused {
			slog.Info("polling resumed")
			paused = false
			ticker.Reset(c.pollInterval)
		}

		c.poll()

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Client) poll() {
	var wg sync.WaitGroup
	for _, serviceType := range []ServiceType{ServiceAll, ServiceMainline, ServiceSuburban, ServiceDART} {
		wg.Go(func() { refresh(c, stationsQuery(serviceType)) })
		wg.Go(func() { refresh(c, trainsQuery(serviceType)) })
	}
	wg.Wait()
}
