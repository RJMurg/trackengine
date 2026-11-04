package irishrail

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

const ns = `xmlns="http://api.irishrail.ie/realtime/"`

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type testTrain struct{ status, message string }

func trainsXML(trains ...testTrain) []byte {
	var items strings.Builder
	for _, train := range trains {
		fmt.Fprintf(&items, `<objTrainPositions>
			<TrainStatus>%s</TrainStatus><TrainLatitude>53.3</TrainLatitude><TrainLongitude>-6.2</TrainLongitude>
			<TrainCode>P709</TrainCode><TrainDate>28 Oct 2026</TrainDate>
			<PublicMessage>%s</PublicMessage><Direction>Southbound</Direction>
		</objTrainPositions>`, train.status, train.message)
	}
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="utf-8"?><ArrayOfObjTrainPositions %s>%s</ArrayOfObjTrainPositions>`, ns, items.String())
}

func ptr[T any](value T) *T {
	return &value
}

func mustTrains(t *testing.T, data []byte) []Train {
	t.Helper()
	trains, err := parseTrains(data)
	if err != nil {
		t.Fatal(err)
	}
	return trains
}

func TestToISODate(t *testing.T) {
	for input, want := range map[string]string{"28 Oct 2026": "2026-10-28", "3 Aug 2023": "2023-08-03"} {
		if got := ToISODate(input); got == nil || *got != want {
			t.Errorf("%s: got %v", input, got)
		}
	}
	if got := ToISODate("nonsense"); got != nil {
		t.Errorf("got %s", *got)
	}
}

func TestParsesEveryTrainInARealResponse(t *testing.T) {
	trains := mustTrains(t, fixture(t, "trains.xml"))
	if len(trains) != 73 {
		t.Fatalf("got %d trains", len(trains))
	}
	for _, train := range trains {
		if train.Origin == nil || train.Destination == nil || *train.Destination != strings.TrimSpace(*train.Destination) {
			t.Errorf("bad route for %s", train.TrainCode)
		}
	}
}

func TestParsesARunningTrain(t *testing.T) {
	trains := mustTrains(t, trainsXML(testTrain{"R", `P709\n11:05 - Dundalk to Dublin Connolly (-2 mins late)\nDeparted Dundalk next stop Drogheda`}))
	want := Train{
		TrainCode:      "P709",
		TrainDate:      ptr("2026-10-28"),
		Direction:      "Southbound",
		CurrentStatus:  "Running",
		Origin:         ptr("Dundalk"),
		Destination:    ptr("Dublin Connolly"),
		OriginTime:     ptr("11:05"),
		Late:           ptr(-2),
		CurrentMessage: ptr("Departed Dundalk next stop Drogheda"),
		Latitude:       53.3,
		Longitude:      -6.2,
		PublicMessage:  "P709\n11:05 - Dundalk to Dublin Connolly (-2 mins late)\nDeparted Dundalk next stop Drogheda",
	}
	if !reflect.DeepEqual(trains[0], want) {
		t.Fatalf("got %+v", trains[0])
	}
}

func TestParsesATerminatedTrainWithoutASpaceBeforeTheDelay(t *testing.T) {
	train := mustTrains(t, trainsXML(testTrain{"T", `E260\n10:33 - Dublin Connolly to Bray(8 mins late)\nTERMINATED Bray at 11:25`}))[0]
	if *train.Destination != "Bray" || *train.Late != 8 || *train.DestinationTime != "11:25" || train.CurrentMessage != nil {
		t.Fatalf("got %+v", train)
	}
}

func TestParsesATrainThatHasNotDeparted(t *testing.T) {
	train := mustTrains(t, trainsXML(testTrain{"N", `A213\nCork to Dublin Heuston\nExpected Departure 11:25`}))[0]
	if train.CurrentStatus != "Not running" || *train.Origin != "Cork" || *train.Destination != "Dublin Heuston" || *train.OriginTime != "11:25" || train.Late != nil {
		t.Fatalf("got %+v", train)
	}
}

func TestHandlesNoTrains(t *testing.T) {
	trains := mustTrains(t, fmt.Appendf(nil, `<ArrayOfObjTrainPositions %s />`, ns))
	if trains == nil || len(trains) != 0 {
		t.Fatalf("got %#v, want an empty list", trains)
	}
}

func TestKeepsUnknownStatusesAndMalformedMessages(t *testing.T) {
	trains := mustTrains(t, trainsXML(testTrain{"X", "Something new"}, testTrain{"R", `P1\ngarbage`}))
	if trains[0].CurrentStatus != "X" || trains[0].Origin != nil || trains[1].Origin != nil || trains[1].Late != nil {
		t.Fatalf("got %+v", trains)
	}
}

func TestRejectsBodiesThatAreNotTheExpectedDocument(t *testing.T) {
	for name, body := range map[string]string{
		"html":       "<html><body><br>down</body></html>",
		"plain text": "Service unavailable",
		"empty":      "",
		"wrong root": `<ArrayOfObjStation />`,
		"truncated":  `<ArrayOfObjTrainPositions><objTrainPositions>`,
	} {
		if trains, err := parseTrains([]byte(body)); err == nil {
			t.Errorf("%s: got %v, want an error", name, trains)
		}
	}
}

func TestSummariseRoutes(t *testing.T) {
	trains := mustTrains(t, trainsXML(
		testTrain{"R", `A\n10:00 - Bray to Howth (0 mins late)\nx`},
		testTrain{"T", `B\n09:00 - Bray to Howth(1 mins late)\nTERMINATED Howth at 10:00`},
		testTrain{"R", `C\n10:00 - Howth to Bray (0 mins late)\nx`},
	))
	want := []Route{
		{ptr("Bray"), ptr("Howth"), "Southbound", 2},
		{ptr("Howth"), ptr("Bray"), "Southbound", 1},
	}
	if got := SummariseRoutes(trains); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestParsesStations(t *testing.T) {
	stations, err := parseStations(fixture(t, "stations.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(stations) != 171 {
		t.Fatalf("got %d stations", len(stations))
	}
	want := Station{Name: "Belfast", Code: "BFSTC", ID: 228, Latitude: 54.6123, Longitude: -5.91744}
	if stations[0] != want {
		t.Fatalf("got %+v", stations[0])
	}
}

func TestDedupesStationsKeepingTheLowestID(t *testing.T) {
	stations, err := parseStations(fixture(t, "stations.xml"))
	if err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for _, station := range DedupeStations(stations) {
		if seen[station.Name] {
			t.Errorf("%s appears twice", station.Name)
		}
		seen[station.Name] = true
		if station.Name == "Adamstown" && station.Code != "ADMTN" {
			t.Errorf("got %s", station.Code)
		}
	}
}

func TestParsesStationSearch(t *testing.T) {
	results, err := parseStationsFilter(fixture(t, "filter.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(results, []StationSearchResult{{"Bray", "BRAY"}}) {
		t.Fatalf("got %+v", results)
	}
}

func TestToleratesNbspInStationSearch(t *testing.T) {
	for _, entity := range []string{"&nbsp;", "&amp;nbsp;"} {
		body := fmt.Sprintf(`<ArrayOfObjStationFilter %s><objStationFilter><StationDesc>Dublin%sConnolly</StationDesc><StationCode>CNLLY</StationCode></objStationFilter></ArrayOfObjStationFilter>`, ns, entity)
		results, err := parseStationsFilter([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if results[0].StationName != "Dublin Connolly" {
			t.Errorf("%s: got %q", entity, results[0].StationName)
		}
	}
}

func TestParsesAStationBoard(t *testing.T) {
	board, err := parseStationBoard(fixture(t, "station.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if board.StationName != "Dublin Connolly" || board.StationCode != "CNLLY" || len(board.Trains) != 48 {
		t.Fatalf("got %s %s %d", board.StationName, board.StationCode, len(board.Trains))
	}

	first := board.Trains[0]
	if first.TrainCode != "P412" || first.DueIn != 2 || first.Late != 0 || *first.LastLocation != "Departed North Strand Junction" ||
		*first.ExpectedArrival != "16:13" || *first.ExpectedDeparture != "16:14" {
		t.Fatalf("got %+v", first)
	}

	for _, train := range board.Trains {
		if train.LocationType == LocationOrigin && (train.ExpectedArrival != nil || train.ExpectedDeparture == nil) {
			t.Errorf("origin: %+v", train)
		}
		if train.LocationType == LocationDestination && (train.ExpectedDeparture != nil || train.ExpectedArrival == nil) {
			t.Errorf("destination: %+v", train)
		}
	}
}

func TestEmptyBoardIsNil(t *testing.T) {
	if board, err := parseStationBoard(fmt.Appendf(nil, `<ArrayOfObjStationData %s />`, ns)); err != nil || board != nil {
		t.Fatalf("got %+v, %v", board, err)
	}
}

func TestClassifiesStopsAroundTheCurrentLocation(t *testing.T) {
	stops, err := parseTrainMovements(fixture(t, "movements.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(stops) != 33 || stops[0].StopType != StopCurrent || stops[1].StopType != StopNext {
		t.Fatalf("got %d stops", len(stops))
	}
	for _, stop := range stops[2:] {
		if stop.StopType != StopFuture {
			t.Errorf("%s is %s", stop.LocationCode, stop.StopType)
		}
	}
	if stops[0].ScheduledArrival != nil || stops[len(stops)-1].ScheduledDeparture != nil {
		t.Error("origin arrival and destination departure should be left out")
	}
}

func TestMarksStopsOfAFinishedTrainAsPast(t *testing.T) {
	stops, err := parseTrainMovements(fixture(t, "movements-complete.xml"))
	if err != nil {
		t.Fatal(err)
	}

	origin := stops[0]
	if origin.LocationType != LocationOrigin || origin.StopType != StopPast || *origin.Departure != "12:26:00" || *origin.AutoDepart != false {
		t.Fatalf("got %+v", origin)
	}
}

func TestUnknownTrainIsNil(t *testing.T) {
	if stops, err := parseTrainMovements(fmt.Appendf(nil, `<ArrayOfObjTrainMovements %s />`, ns)); err != nil || stops != nil {
		t.Fatalf("got %+v, %v", stops, err)
	}
}
