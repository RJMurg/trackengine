package api

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"git.rjm.ie/rjmurg/trackengine/internal/irishrail"
)

// Parsing and validation of user-supplied path parameters

var serviceTypes = map[string]irishrail.ServiceType{
	"all": irishrail.ServiceAll, "a": irishrail.ServiceAll,
	"main": irishrail.ServiceMainline, "mainline": irishrail.ServiceMainline, "m": irishrail.ServiceMainline,
	"suburban": irishrail.ServiceSuburban, "sub": irishrail.ServiceSuburban, "s": irishrail.ServiceSuburban,
	"dart": irishrail.ServiceDART, "d": irishrail.ServiceDART,
}

var serviceTypeNames = []struct {
	serviceType irishrail.ServiceType
	name        string
}{
	{irishrail.ServiceMainline, "Mainline"},
	{irishrail.ServiceSuburban, "Suburban"},
	{irishrail.ServiceDART, "DART"},
}

func parseServiceType(value string) (irishrail.ServiceType, error) {
	serviceType, ok := serviceTypes[strings.ToLower(value)]
	if !ok {
		return "", badRequest(fmt.Sprintf("Invalid type '%s', expected one of: all, mainline, suburban, dart", value))
	}
	return serviceType, nil
}

var digits = regexp.MustCompile(`^\d+$`)

// parseMinutes defaults to 90: the upstream API looks between 1 and 90 minutes
// ahead
func parseMinutes(value string) (int, error) {
	if value == "" {
		return 90, nil
	}

	minutes, err := strconv.Atoi(value)
	if !digits.MatchString(value) || err != nil || minutes < 1 || minutes > 90 {
		return 0, badRequest("Time must be a whole number of minutes between 1 and 90")
	}
	return minutes, nil
}

var trainID = regexp.MustCompile(`^[A-Z0-9]{1,8}$`)

func parseTrainID(value string) (string, error) {
	id := strings.ToUpper(strings.TrimSpace(value))
	if !trainID.MatchString(id) {
		return "", badRequest(fmt.Sprintf("Invalid train ID '%s'", value))
	}
	return id, nil
}

// parseHistoryDate accepts DD-MM-YYYY or YYYY-MM-DD and returns the upstream
// "DD Mon YYYY" format
func parseHistoryDate(value string) (string, error) {
	for _, layout := range []string{"02-01-2006", "2006-01-02"} {
		if date, err := time.Parse(layout, value); err == nil {
			return date.Format("02 Jan 2006"), nil
		}
	}
	return "", badRequest(fmt.Sprintf("Invalid date '%s', expected DD-MM-YYYY", value))
}

// parseIncludeTimingPoints treats 'all'/'a' as including timing points, and
// 'stops'/'s' as leaving them out
func parseIncludeTimingPoints(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "", "all", "a":
		return true, nil
	case "stops", "s":
		return false, nil
	default:
		return false, badRequest(fmt.Sprintf("Invalid history type '%s', expected 'all' or 'stops'", value))
	}
}
