package irishrail

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Functions turning Irish Rail XML into TrackEngine JSON. A body that isn't the
// expected document is an error, but odd data inside one isn't: unparseable
// fields come back as null instead.

type stationsDocument struct {
	XMLName xml.Name     `xml:"ArrayOfObjStation"`
	Items   []rawStation `xml:"objStation"`
}

type rawStation struct {
	Desc      string `xml:"StationDesc"`
	Code      string `xml:"StationCode"`
	ID        string `xml:"StationId"`
	Alias     string `xml:"StationAlias"`
	Latitude  string `xml:"StationLatitude"`
	Longitude string `xml:"StationLongitude"`
}

type stationsFilterDocument struct {
	XMLName xml.Name           `xml:"ArrayOfObjStationFilter"`
	Items   []rawStationFilter `xml:"objStationFilter"`
}

type rawStationFilter struct {
	Desc string `xml:"StationDesc"`
	Code string `xml:"StationCode"`
}

type trainsDocument struct {
	XMLName xml.Name   `xml:"ArrayOfObjTrainPositions"`
	Items   []rawTrain `xml:"objTrainPositions"`
}

type rawTrain struct {
	Status        string `xml:"TrainStatus"`
	Latitude      string `xml:"TrainLatitude"`
	Longitude     string `xml:"TrainLongitude"`
	Code          string `xml:"TrainCode"`
	Date          string `xml:"TrainDate"`
	PublicMessage string `xml:"PublicMessage"`
	Direction     string `xml:"Direction"`
}

type stationBoardDocument struct {
	XMLName xml.Name      `xml:"ArrayOfObjStationData"`
	Items   []rawBoardRow `xml:"objStationData"`
}

type rawBoardRow struct {
	StationFullName string `xml:"Stationfullname"`
	StationCode     string `xml:"Stationcode"`
	TrainCode       string `xml:"Traincode"`
	TrainDate       string `xml:"Traindate"`
	Origin          string `xml:"Origin"`
	Destination     string `xml:"Destination"`
	OriginTime      string `xml:"Origintime"`
	DestinationTime string `xml:"Destinationtime"`
	Status          string `xml:"Status"`
	LastLocation    string `xml:"Lastlocation"`
	DueIn           string `xml:"Duein"`
	Late            string `xml:"Late"`
	ExpArrival      string `xml:"Exparrival"`
	ExpDepart       string `xml:"Expdepart"`
	SchArrival      string `xml:"Scharrival"`
	SchDepart       string `xml:"Schdepart"`
	Direction       string `xml:"Direction"`
	TrainType       string `xml:"Traintype"`
	LocationType    string `xml:"Locationtype"`
}

type movementsDocument struct {
	XMLName xml.Name      `xml:"ArrayOfObjTrainMovements"`
	Items   []rawMovement `xml:"objTrainMovements"`
}

type rawMovement struct {
	LocationCode       string `xml:"LocationCode"`
	LocationFullName   string `xml:"LocationFullName"`
	LocationOrder      string `xml:"LocationOrder"`
	LocationType       string `xml:"LocationType"`
	TrainOrigin        string `xml:"TrainOrigin"`
	TrainDestination   string `xml:"TrainDestination"`
	ScheduledArrival   string `xml:"ScheduledArrival"`
	ScheduledDeparture string `xml:"ScheduledDeparture"`
	ExpectedArrival    string `xml:"ExpectedArrival"`
	ExpectedDeparture  string `xml:"ExpectedDeparture"`
	Arrival            string `xml:"Arrival"`
	Departure          string `xml:"Departure"`
	AutoArrival        string `xml:"AutoArrival"`
	AutoDepart         string `xml:"AutoDepart"`
	StopType           string `xml:"StopType"`
}

// decode rejects anything but a well-formed document with the expected root
// element, so an HTML error page isn't mistaken for an empty result
func decode[T any](data []byte) (T, error) {
	var doc T
	decoder := xml.NewDecoder(bytes.NewReader(data))
	// Station names sometimes contain this HTML entity, which isn't valid XML
	decoder.Entity = map[string]string{"nbsp": " "}
	if err := decoder.Decode(&doc); err != nil {
		return doc, fmt.Errorf("decoding %T: %w", doc, err)
	}
	return doc, nil
}

func text(value string) string {
	return strings.TrimSpace(value)
}

func optionalText(value string) *string {
	if value = text(value); value != "" {
		return &value
	}
	return nil
}

func textPtr(value string) *string {
	value = text(value)
	return &value
}

func toNumber(value string) float64 {
	parsed, err := strconv.ParseFloat(text(value), 64)
	if err != nil || math.IsInf(parsed, 0) || math.IsNaN(parsed) {
		return 0
	}
	return parsed
}

func toInt(value string) int {
	return int(toNumber(value))
}

var months = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

var irishRailDate = regexp.MustCompile(`^(\d{1,2}) ([A-Za-z]{3}) (\d{4})$`)

// ToISODate converts "28 Oct 2026" to "2026-10-28", or nil if it can't
func ToISODate(date string) *string {
	match := irishRailDate.FindStringSubmatch(text(date))
	if match == nil {
		return nil
	}

	month := slices.Index(months, strings.ToLower(match[2]))
	if month == -1 {
		return nil
	}

	day, _ := strconv.Atoi(match[1])
	iso := fmt.Sprintf("%s-%02d-%02d", match[3], month+1, day)
	return &iso
}

func locationTypeName(code string) string {
	switch code {
	case "O":
		return LocationOrigin
	case "D":
		return LocationDestination
	case "S":
		return LocationStop
	case "T":
		return LocationTimingPoint
	default:
		return code
	}
}

// STATIONS

func parseStations(data []byte) ([]Station, error) {
	doc, err := decode[stationsDocument](data)
	if err != nil {
		return nil, err
	}

	stations := make([]Station, 0, len(doc.Items))
	for _, station := range doc.Items {
		stations = append(stations, Station{
			Name:      text(station.Desc),
			Code:      text(station.Code),
			ID:        toInt(station.ID),
			Alias:     optionalText(station.Alias),
			Latitude:  toNumber(station.Latitude),
			Longitude: toNumber(station.Longitude),
		})
	}
	return stations, nil
}

// DedupeStations handles the station list containing a few stations several
// times under different codes (e.g. Adamstown is ADMTN, ADAMF and ADAMS). It
// keeps the lowest ID, which is the code the upstream API itself reports for
// the station.
func DedupeStations(stations []Station) []Station {
	positions := make(map[string]int, len(stations))
	unique := make([]Station, 0, len(stations))

	for _, station := range stations {
		position, ok := positions[station.Name]
		if !ok {
			positions[station.Name] = len(unique)
			unique = append(unique, station)
		} else if station.ID < unique[position].ID {
			unique[position] = station
		}
	}

	return unique
}

func parseStationsFilter(data []byte) ([]StationSearchResult, error) {
	doc, err := decode[stationsFilterDocument](data)
	if err != nil {
		return nil, err
	}

	results := make([]StationSearchResult, 0, len(doc.Items))
	for _, station := range doc.Items {
		results = append(results, StationSearchResult{
			StationName: strings.ReplaceAll(text(station.Desc), "&nbsp;", " "),
			StationCode: text(station.Code),
		})
	}
	return results, nil
}

// TRAINS

var statusNames = map[string]string{
	"N": StatusNotRunning,
	"R": StatusRunning,
	"T": StatusTerminated,
}

// "11:05 - Dundalk to Dublin Connolly (0 mins late)"; the space before the
// bracket is missing on terminated trains
var (
	journey           = regexp.MustCompile(`^(\d{1,2}:\d{2}) - (.+?) to (.+?)\s*\((-?\d+) mins? late\)$`)
	notRunningRoute   = regexp.MustCompile(`^(.+?) to (.+)$`)
	expectedDeparture = regexp.MustCompile(`^Expected Departure (\d{1,2}:\d{2})$`)
	terminated        = regexp.MustCompile(`^TERMINATED .+ at (\d{1,2}:\d{2})$`)
)

// applyPublicMessage fills in what's only available in the public message, which
// has three lines separated by a literal "\n":
//
//	Running:     "P709\n11:05 - Dundalk to Dublin Connolly (0 mins late)\nDeparted Dundalk next stop Drogheda"
//	Not running: "A213\nCork to Dublin Heuston\nExpected Departure 11:25"
//	Terminated:  "E260\n10:33 - Dublin Connolly to Bray(8 mins late)\nTERMINATED Bray at 11:25"
func applyPublicMessage(train *Train, lines []string) {
	var journeyLine, statusLine string
	if len(lines) > 1 {
		journeyLine = lines[1]
	}
	if len(lines) > 2 {
		statusLine = lines[2]
	}

	if train.CurrentStatus == StatusNotRunning {
		if route := notRunningRoute.FindStringSubmatch(journeyLine); route != nil {
			train.Origin, train.Destination = &route[1], &route[2]
		}
		if departure := expectedDeparture.FindStringSubmatch(statusLine); departure != nil {
			train.OriginTime = &departure[1]
		}
		return
	}

	if match := journey.FindStringSubmatch(journeyLine); match != nil {
		train.OriginTime, train.Origin, train.Destination = &match[1], &match[2], &match[3]
		if late, err := strconv.Atoi(match[4]); err == nil {
			train.Late = &late
		}
	}

	if train.CurrentStatus == StatusTerminated {
		if match := terminated.FindStringSubmatch(statusLine); match != nil {
			train.DestinationTime = &match[1]
		}
	} else if statusLine != "" {
		train.CurrentMessage = &statusLine
	}
}

func parseTrains(data []byte) ([]Train, error) {
	doc, err := decode[trainsDocument](data)
	if err != nil {
		return nil, err
	}

	trains := make([]Train, 0, len(doc.Items))
	for _, raw := range doc.Items {
		status := text(raw.Status)
		if name, ok := statusNames[status]; ok {
			status = name
		}

		lines := strings.Split(text(raw.PublicMessage), `\n`)
		for i, line := range lines {
			lines[i] = text(line)
		}

		train := Train{
			TrainCode:     text(raw.Code),
			TrainDate:     ToISODate(raw.Date),
			Direction:     text(raw.Direction),
			CurrentStatus: status,
			Latitude:      toNumber(raw.Latitude),
			Longitude:     toNumber(raw.Longitude),
			PublicMessage: strings.Join(lines, "\n"),
		}
		applyPublicMessage(&train, lines)
		trains = append(trains, train)
	}
	return trains, nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// SummariseRoutes groups the current trains into unique
// origin/destination/direction routes
func SummariseRoutes(trains []Train) []Route {
	positions := make(map[string]int)
	routes := make([]Route, 0)

	for _, train := range trains {
		key := strings.Join([]string{deref(train.Origin), deref(train.Destination), train.Direction}, "|")
		if position, ok := positions[key]; ok {
			routes[position].Amount++
			continue
		}

		positions[key] = len(routes)
		routes = append(routes, Route{Origin: train.Origin, Destination: train.Destination, Direction: train.Direction, Amount: 1})
	}

	return routes
}

// STATION BOARDS

// parseStationBoard returns nil when the station has no trains in the requested
// window
func parseStationBoard(data []byte) (*StationBoard, error) {
	doc, err := decode[stationBoardDocument](data)
	if err != nil {
		return nil, err
	}
	if len(doc.Items) == 0 {
		return nil, nil
	}

	trains := make([]StationTrain, 0, len(doc.Items))
	for _, row := range doc.Items {
		locationType := locationTypeName(text(row.LocationType))
		train := StationTrain{
			TrainCode:       text(row.TrainCode),
			TrainDate:       ToISODate(row.TrainDate),
			Origin:          text(row.Origin),
			Destination:     text(row.Destination),
			OriginTime:      text(row.OriginTime),
			DestinationTime: text(row.DestinationTime),
			Status:          text(row.Status),
			LastLocation:    optionalText(row.LastLocation),
			DueIn:           toInt(row.DueIn),
			Late:            toInt(row.Late),
			Direction:       text(row.Direction),
			TrainType:       text(row.TrainType),
			LocationType:    locationType,
		}

		// Trains don't arrive at their origin or depart from their destination
		if locationType != LocationOrigin {
			train.ExpectedArrival = textPtr(row.ExpArrival)
			train.ScheduledArrival = textPtr(row.SchArrival)
		}
		if locationType != LocationDestination {
			train.ExpectedDeparture = textPtr(row.ExpDepart)
			train.ScheduledDeparture = textPtr(row.SchDepart)
		}

		trains = append(trains, train)
	}

	first := doc.Items[0]
	return &StationBoard{
		StationName: text(first.StationFullName),
		StationCode: text(first.StationCode),
		Trains:      trains,
	}, nil
}

// TRAIN MOVEMENTS

func autoFlag(value string) *bool {
	var flag bool
	switch text(value) {
	case "1":
		flag = true
	case "0":
		flag = false
	default:
		return nil
	}
	return &flag
}

func stopType(row rawMovement, order int, currentOrder *int, recorded bool) string {
	switch text(row.StopType) {
	case "C":
		return StopCurrent
	case "N":
		return StopNext
	}

	if currentOrder != nil {
		if order < *currentOrder {
			return StopPast
		}
		return StopFuture
	}

	// No current location (finished or not started): fall back to recorded times
	if recorded {
		return StopPast
	}
	return StopFuture
}

// parseTrainMovements returns nil when the train is unknown for that date
func parseTrainMovements(data []byte) ([]TrainStop, error) {
	doc, err := decode[movementsDocument](data)
	if err != nil {
		return nil, err
	}
	if len(doc.Items) == 0 {
		return nil, nil
	}

	var currentOrder *int
	for _, row := range doc.Items {
		if text(row.StopType) == "C" {
			order := toInt(row.LocationOrder)
			currentOrder = &order
			break
		}
	}

	stops := make([]TrainStop, 0, len(doc.Items))
	for _, row := range doc.Items {
		locationType := locationTypeName(text(row.LocationType))
		order := toInt(row.LocationOrder)
		arrival := optionalText(row.Arrival)
		departure := optionalText(row.Departure)

		stop := TrainStop{
			LocationCode:     text(row.LocationCode),
			LocationFullName: text(row.LocationFullName),
			LocationOrder:    order,
			LocationType:     locationType,
			Origin:           text(row.TrainOrigin),
			Destination:      text(row.TrainDestination),
			StopType:         stopType(row, order, currentOrder, arrival != nil || departure != nil),
			// Actual times only exist once the train has passed the location
			Arrival:     arrival,
			Departure:   departure,
			AutoArrival: autoFlag(row.AutoArrival),
			AutoDepart:  autoFlag(row.AutoDepart),
		}

		if locationType != LocationOrigin {
			stop.ScheduledArrival = textPtr(row.ScheduledArrival)
			stop.ExpectedArrival = textPtr(row.ExpectedArrival)
		}
		if locationType != LocationDestination {
			stop.ScheduledDeparture = textPtr(row.ScheduledDeparture)
			stop.ExpectedDeparture = textPtr(row.ExpectedDeparture)
		}

		stops = append(stops, stop)
	}

	return stops, nil
}
