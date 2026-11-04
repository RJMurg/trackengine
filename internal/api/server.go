// Package api serves the TrackEngine REST API.
package api

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"git.rjm.ie/rjmurg/trackengine/internal/irishrail"
)

// The API schema, served at the root. TestSchemaMatchesRoutes keeps it in step
// with the routes below.
//
//go:embed openapi.json
var schema []byte

type Options struct {
	Client *irishrail.Client
	// Requests per minute per IP; 0 disables rate limiting
	RateLimitPerMinute int
	// Number of proxies in front of us, so rate limiting sees real IPs
	TrustProxyHops int
	// Path the proxy mounts us at, which it forwards unchanged, e.g. /trackengine
	BasePath string
	// Upstream latency above which /other/status reports 'slow'; defaults to 1s
	SlowThreshold time.Duration
}

type server struct {
	client        *irishrail.Client
	slowThreshold time.Duration
	mux           *http.ServeMux
	routes        []string
}

func New(options Options) http.Handler {
	handler, _ := build(options)
	return handler
}

func build(options Options) (http.Handler, []string) {
	s := &server{client: options.Client, slowThreshold: options.SlowThreshold, mux: http.NewServeMux()}
	if s.slowThreshold == 0 {
		s.slowThreshold = time.Second
	}

	s.route("/{$}", func(w http.ResponseWriter, _ *http.Request) error {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, err := w.Write(schema)
		return err
	})

	// STATION endpoints
	s.route("/stations", s.stations)
	s.route("/stations/type/{stationType}", s.stationsOfType)
	s.route("/stations/code/{stationCode}", s.stationByCode)
	s.route("/stations/code/{stationCode}/{time}", s.stationByCode)
	s.route("/stations/name/{stationName}", s.stationByName)
	s.route("/stations/name/{stationName}/{time}", s.stationByName)
	s.route("/stations/filter/{text}", s.stationSearch)
	s.route("/stations/info/{stationCode}", s.stationInfo)

	// TRAIN endpoints
	s.route("/trains", s.trains)
	s.route("/trains/id/{id}", s.trainByID)
	s.route("/trains/type/{type}", s.trainsOfType)
	s.route("/trains/routes", s.trainRoutes)
	s.route("/trains/history/{id}/{date}", s.trainHistory)
	s.route("/trains/history/{id}/{date}/{type}", s.trainHistory)

	// OTHER endpoints
	s.route("/other/status", s.upstreamStatus)
	s.route("/other/network", s.networkStats)

	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, notFound("Endpoint not found"))
	})

	var limited http.Handler = s.mux
	if options.RateLimitPerMinute > 0 {
		limited = newRateLimiter(options.RateLimitPerMinute, options.TrustProxyHops).middleware(s.mux)
	}

	root := http.NewServeMux()
	// Liveness check for container orchestration; deliberately not rate limited
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	root.Handle("/", limited)

	return recoverPanics(mountAt(options.BasePath, root)), s.routes
}

// mountAt serves next under base as well as at the root, so the container's
// healthcheck and local requests don't need to know about the proxy.
func mountAt(base string, next http.Handler) http.Handler {
	if base == "" {
		return next
	}

	stripped := http.StripPrefix(base, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == base:
			// Without the slash the mux would redirect to the host's root, outside our mount
			r = r.Clone(r.Context())
			r.URL.Path = base + "/"
			r.URL.RawPath = ""
			stripped.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, base+"/"):
			stripped.ServeHTTP(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func (s *server) route(pattern string, handler func(http.ResponseWriter, *http.Request) error) {
	s.routes = append(s.routes, pattern)
	s.mux.HandleFunc("GET "+pattern, func(w http.ResponseWriter, r *http.Request) {
		if err := handler(w, r); err != nil {
			writeError(w, r, err)
		}
	})
}

func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				if err == http.ErrAbortHandler {
					panic(err)
				}
				slog.Error("panic", "method", r.Method, "url", r.URL.String(), "error", err)
				writeJSON(w, http.StatusInternalServerError, errorBody{"Internal server error", http.StatusInternalServerError})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	// Station names contain ampersands, which don't need escaping for an API
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		slog.Error("encoding response", "error", err)
		http.Error(w, `{"message":"Internal server error","status":500}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(bytes.TrimSuffix(body.Bytes(), []byte("\n")))
}

// round matches how averages have always been rounded: halves go up, not away
// from zero
func round(value float64) int {
	return int(math.Floor(value + 0.5))
}

// normaliseName lets station names in the URL match ignoring case and spacing
// around brackets
func normaliseName(name string) string {
	collapsed := strings.Join(strings.Fields(strings.ToLower(name)), " ")
	return strings.ReplaceAll(strings.ReplaceAll(collapsed, "( ", "("), " )", ")")
}

func (s *server) findStationByCode(ctx context.Context, code string) (irishrail.Station, error) {
	stations, err := s.client.AllStationCodes(ctx, irishrail.ServiceAll)
	if err != nil {
		return irishrail.Station{}, err
	}

	code = strings.TrimSpace(code)
	for _, station := range stations {
		if strings.EqualFold(station.Code, code) {
			return station, nil
		}
	}
	return irishrail.Station{}, notFound("Station not found")
}

func (s *server) findStationByName(ctx context.Context, name string) (irishrail.Station, error) {
	stations, err := s.client.Stations(ctx, irishrail.ServiceAll)
	if err != nil {
		return irishrail.Station{}, err
	}

	wanted := normaliseName(name)
	for _, station := range stations {
		if normaliseName(station.Name) == wanted {
			return station, nil
		}
	}
	for _, station := range stations {
		if station.Alias != nil && normaliseName(*station.Alias) == wanted {
			return station, nil
		}
	}
	return irishrail.Station{}, notFound("Station not found, try /stations/filter/:text to search")
}

// boardFor treats a station with nothing due in the window as a valid answer,
// not a 404
func (s *server) boardFor(ctx context.Context, station irishrail.Station, minutes int) (*irishrail.StationBoard, error) {
	board, err := s.client.StationBoard(ctx, station.Code, minutes)
	if err != nil {
		return nil, err
	}
	if board == nil {
		return &irishrail.StationBoard{StationName: station.Name, StationCode: station.Code, Trains: []irishrail.StationTrain{}}, nil
	}
	return board, nil
}

// STATION endpoints

type stationsResponse struct {
	Stations any `json:"stations"`
}

type stationResponse struct {
	Station any `json:"station"`
}

func (s *server) stations(w http.ResponseWriter, r *http.Request) error {
	stations, err := s.client.Stations(r.Context(), irishrail.ServiceAll)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stationsResponse{stations})
	return nil
}

func (s *server) stationsOfType(w http.ResponseWriter, r *http.Request) error {
	serviceType, err := parseServiceType(r.PathValue("stationType"))
	if err != nil {
		return err
	}

	stations, err := s.client.Stations(r.Context(), serviceType)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stationsResponse{stations})
	return nil
}

func (s *server) stationByCode(w http.ResponseWriter, r *http.Request) error {
	minutes, err := parseMinutes(r.PathValue("time"))
	if err != nil {
		return err
	}

	station, err := s.findStationByCode(r.Context(), r.PathValue("stationCode"))
	if err != nil {
		return err
	}

	board, err := s.boardFor(r.Context(), station, minutes)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stationResponse{board})
	return nil
}

func (s *server) stationByName(w http.ResponseWriter, r *http.Request) error {
	minutes, err := parseMinutes(r.PathValue("time"))
	if err != nil {
		return err
	}

	station, err := s.findStationByName(r.Context(), r.PathValue("stationName"))
	if err != nil {
		return err
	}

	board, err := s.boardFor(r.Context(), station, minutes)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stationResponse{board})
	return nil
}

func (s *server) stationSearch(w http.ResponseWriter, r *http.Request) error {
	stations, err := s.client.SearchStations(r.Context(), r.PathValue("text"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stationsResponse{stations})
	return nil
}

type next90Minutes struct {
	Trains      int                     `json:"trains"`
	AverageLate *int                    `json:"averageLate"`
	NextTrain   *irishrail.StationTrain `json:"nextTrain"`
}

type stationInfo struct {
	irishrail.Station
	Types         []string      `json:"types"`
	Next90Minutes next90Minutes `json:"next90Minutes"`
}

func (s *server) stationInfo(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()

	station, err := s.findStationByCode(ctx, r.PathValue("stationCode"))
	if err != nil {
		return err
	}

	var group errgroup.Group
	var board *irishrail.StationBoard
	group.Go(func() (err error) {
		board, err = s.boardFor(ctx, station, 90)
		return err
	})
	typeLists := make([][]irishrail.Station, len(serviceTypeNames))
	for i, serviceType := range serviceTypeNames {
		group.Go(func() (err error) {
			typeLists[i], err = s.client.AllStationCodes(ctx, serviceType.serviceType)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}

	types := []string{}
	for i, list := range typeLists {
		for _, candidate := range list {
			if candidate.Code == station.Code {
				types = append(types, serviceTypeNames[i].name)
				break
			}
		}
	}

	summary := next90Minutes{Trains: len(board.Trains)}
	if len(board.Trains) > 0 {
		total := 0
		for i := range board.Trains {
			train := &board.Trains[i]
			total += train.Late
			if summary.NextTrain == nil || train.DueIn < summary.NextTrain.DueIn {
				summary.NextTrain = train
			}
		}
		average := round(float64(total) / float64(len(board.Trains)))
		summary.AverageLate = &average
	}

	writeJSON(w, http.StatusOK, stationResponse{stationInfo{station, types, summary}})
	return nil
}

// TRAIN endpoints

type trainsResponse struct {
	Trains []irishrail.Train `json:"trains"`
}

type trainResponse struct {
	Train any `json:"train"`
}

func (s *server) trains(w http.ResponseWriter, r *http.Request) error {
	trains, err := s.client.Trains(r.Context(), irishrail.ServiceAll)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, trainsResponse{trains})
	return nil
}

func (s *server) trainByID(w http.ResponseWriter, r *http.Request) error {
	id, err := parseTrainID(r.PathValue("id"))
	if err != nil {
		return err
	}

	trains, err := s.client.Trains(r.Context(), irishrail.ServiceAll)
	if err != nil {
		return err
	}

	for _, train := range trains {
		if strings.ToUpper(train.TrainCode) == id {
			writeJSON(w, http.StatusOK, trainResponse{train})
			return nil
		}
	}
	return notFound("Train not found")
}

func (s *server) trainsOfType(w http.ResponseWriter, r *http.Request) error {
	serviceType, err := parseServiceType(r.PathValue("type"))
	if err != nil {
		return err
	}

	trains, err := s.client.Trains(r.Context(), serviceType)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, trainsResponse{trains})
	return nil
}

func (s *server) trainRoutes(w http.ResponseWriter, r *http.Request) error {
	trains, err := s.client.Trains(r.Context(), irishrail.ServiceAll)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string][]irishrail.Route{"routes": irishrail.SummariseRoutes(trains)})
	return nil
}

func (s *server) trainHistory(w http.ResponseWriter, r *http.Request) error {
	id, err := parseTrainID(r.PathValue("id"))
	if err != nil {
		return err
	}
	date, err := parseHistoryDate(r.PathValue("date"))
	if err != nil {
		return err
	}
	includeTimingPoints, err := parseIncludeTimingPoints(r.PathValue("type"))
	if err != nil {
		return err
	}

	stops, err := s.client.TrainMovements(r.Context(), id, date, includeTimingPoints)
	if err != nil {
		return err
	}
	if stops == nil {
		return notFound("Train not found")
	}
	writeJSON(w, http.StatusOK, trainResponse{stops})
	return nil
}

// OTHER endpoints

type statusDown struct {
	Message   string `json:"message"`
	Status    int    `json:"status"`
	Upstream  string `json:"upstream"`
	Timestamp string `json:"timestamp"`
}

type statusUp struct {
	Upstream  string `json:"upstream"`
	DelayMs   int64  `json:"delayMs"`
	Timestamp string `json:"timestamp"`
}

func timestamp() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func (s *server) upstreamStatus(w http.ResponseWriter, r *http.Request) error {
	start := time.Now()

	// Deliberately uncached, so this measures Irish Rail itself
	if _, err := s.client.Request(r.Context(), "getStationsFilterXML", url.Values{"StationText": {"bray"}}); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, statusDown{err.Error(), http.StatusServiceUnavailable, "down", timestamp()})
		return nil
	}
	delay := time.Since(start)

	upstream := "ok"
	if delay > s.slowThreshold {
		upstream = "slow"
	}
	writeJSON(w, http.StatusOK, statusUp{upstream, delay.Milliseconds(), timestamp()})
	return nil
}

type networkStats struct {
	Stations     int  `json:"stations"`
	Trains       int  `json:"trains"`
	Running      int  `json:"running"`
	AverageDelay *int `json:"averageDelay"`
}

func (s *server) networkStats(w http.ResponseWriter, r *http.Request) error {
	var group errgroup.Group
	var stations []irishrail.Station
	var trains []irishrail.Train
	group.Go(func() (err error) {
		stations, err = s.client.Stations(r.Context(), irishrail.ServiceAll)
		return err
	})
	group.Go(func() (err error) {
		trains, err = s.client.Trains(r.Context(), irishrail.ServiceAll)
		return err
	})
	if err := group.Wait(); err != nil {
		return err
	}

	stats := networkStats{Stations: len(stations), Trains: len(trains)}
	total, delays := 0, 0
	for _, train := range trains {
		if train.CurrentStatus != irishrail.StatusRunning {
			continue
		}
		stats.Running++
		if train.Late != nil {
			total += *train.Late
			delays++
		}
	}
	if delays > 0 {
		average := round(float64(total) / float64(delays))
		stats.AverageDelay = &average
	}

	writeJSON(w, http.StatusOK, stats)
	return nil
}
