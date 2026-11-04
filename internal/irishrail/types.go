package irishrail

// Shapes returned by the TrackEngine API. Times are Irish local time ("HH:MM" or
// "HH:MM:SS"), dates are ISO "YYYY-MM-DD". Pointers without omitempty are null
// when unknown; pointers with omitempty are left out, and can still be empty.

type Station struct {
	Name      string  `json:"name"`
	Code      string  `json:"code"`
	ID        int     `json:"id"`
	Alias     *string `json:"alias"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type StationSearchResult struct {
	StationName string `json:"stationName"`
	StationCode string `json:"stationCode"`
}

const (
	StatusRunning    = "Running"
	StatusNotRunning = "Not running"
	StatusTerminated = "Terminated"
)

type Train struct {
	TrainCode       string  `json:"trainCode"`
	TrainDate       *string `json:"trainDate"`
	Direction       string  `json:"direction"`
	CurrentStatus   string  `json:"currentStatus"`
	Origin          *string `json:"origin"`
	Destination     *string `json:"destination"`
	OriginTime      *string `json:"originTime"`
	Late            *int    `json:"late,omitempty"`
	DestinationTime *string `json:"destinationTime,omitempty"`
	CurrentMessage  *string `json:"currentMessage,omitempty"`
	Latitude        float64 `json:"latitude"`
	Longitude       float64 `json:"longitude"`
	PublicMessage   string  `json:"publicMessage"`
}

const (
	LocationOrigin      = "Origin"
	LocationDestination = "Destination"
	LocationStop        = "Stop"
	LocationTimingPoint = "Timing Point"
)

type StationTrain struct {
	TrainCode          string  `json:"trainCode"`
	TrainDate          *string `json:"trainDate"`
	Origin             string  `json:"origin"`
	Destination        string  `json:"destination"`
	OriginTime         string  `json:"originTime"`
	DestinationTime    string  `json:"destinationTime"`
	Status             string  `json:"status"`
	LastLocation       *string `json:"lastLocation"`
	DueIn              int     `json:"dueIn"`
	Late               int     `json:"late"`
	Direction          string  `json:"direction"`
	TrainType          string  `json:"trainType"`
	LocationType       string  `json:"locationType"`
	ExpectedArrival    *string `json:"expectedArrival,omitempty"`
	ScheduledArrival   *string `json:"scheduledArrival,omitempty"`
	ExpectedDeparture  *string `json:"expectedDeparture,omitempty"`
	ScheduledDeparture *string `json:"scheduledDeparture,omitempty"`
}

type StationBoard struct {
	StationName string         `json:"stationName"`
	StationCode string         `json:"stationCode"`
	Trains      []StationTrain `json:"trains"`
}

const (
	StopPast    = "Past"
	StopCurrent = "Current"
	StopNext    = "Next"
	StopFuture  = "Future"
)

type TrainStop struct {
	LocationCode       string  `json:"locationCode"`
	LocationFullName   string  `json:"locationFullName"`
	LocationOrder      int     `json:"locationOrder"`
	LocationType       string  `json:"locationType"`
	Origin             string  `json:"origin"`
	Destination        string  `json:"destination"`
	StopType           string  `json:"stopType"`
	ScheduledArrival   *string `json:"scheduledArrival,omitempty"`
	ExpectedArrival    *string `json:"expectedArrival,omitempty"`
	ScheduledDeparture *string `json:"scheduledDeparture,omitempty"`
	ExpectedDeparture  *string `json:"expectedDeparture,omitempty"`
	Arrival            *string `json:"arrival,omitempty"`
	Departure          *string `json:"departure,omitempty"`
	AutoArrival        *bool   `json:"autoArrival,omitempty"`
	AutoDepart         *bool   `json:"autoDepart,omitempty"`
}

type Route struct {
	Origin      *string `json:"origin"`
	Destination *string `json:"destination"`
	Direction   string  `json:"direction"`
	Amount      int     `json:"amount"`
}

// ServiceType is the single-letter code the upstream API uses for station and
// train types
type ServiceType string

const (
	ServiceAll      ServiceType = "A"
	ServiceMainline ServiceType = "M"
	ServiceSuburban ServiceType = "S"
	ServiceDART     ServiceType = "D"
)
