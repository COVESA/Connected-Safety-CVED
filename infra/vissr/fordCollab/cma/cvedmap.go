/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
*
* The mapping from the vehicle server data points to the CVED (v0.3.1) data points, and the construction of the
* two emergency messages that the Crash Monitor Agent (CMA) sends to the cloud server.
**/

package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	cvedIncident   = "CVED.AutomatedCrashNotification.CrashIncident"
	cvedOccupant   = cvedIncident + ".Occupants.Occupant%d.CrashPersonRole" // %d = occupant number [1..5]
	cvedTimeSeries = cvedIncident + ".CrashVehicle.CrashPulse.TimeSeries"

	messageIdPath     = "EmergencyMessageId" // set by the CMA, same value in both messages
	incidentTimePath  = "IncidentDateTime"   // set by the CMA to the time stamp of the airbag event
	occupantCountPath = "Vehicle.Occupant.Count"

	maxOccupants   = 5 // the vehicle server has the trees Occupant1..Occupant5
	timeSeriesSize = 3 // number of values in a time series
)

// EmergencyData maps a data point on the vehicle server to a CVED data point.
type EmergencyData struct {
	Vehicle string
	Cloud   string
}

// emergencyData1 contains the most critical crash data, sent first.
var emergencyData1 = []EmergencyData{
	{messageIdPath, cvedIncident + ".IncidentID"},
	{"Vehicle.CurrentLocation.Latitude", cvedIncident + ".Location.Latitude"},
	{"Vehicle.CurrentLocation.Longitude", cvedIncident + ".Location.Longitude"},
	{"Vehicle.VehicleIdentification.LicensePlate", cvedIncident + ".CrashVehicle.Registration.PlateNumber"},
	{"Vehicle.VehicleIdentification.VIN", cvedIncident + ".CrashVehicle.VIN"},
	{occupantCountPath, cvedIncident + ".Occupants.NumOfOccupants"},
	{incidentTimePath, cvedIncident + ".IncidentDateTime"},
}

// occupantData contains the data of one occupant, sent in the context message. The root node Occupant of the vehicle
// path is replaced by OccupantX, and the CVED path is set for Occupant X, where X = [1..Vehicle.Occupant.Count].
var occupantData = []EmergencyData{
	{"Occupant.Identification.LicenseId", cvedOccupant + ".Person.DriverLicense.DriverLicenseID"},
	{"Occupant.Identification.Name", cvedOccupant + ".Person.PersonFullName"},
	{"Occupant.Position.SeatPosition.Row", cvedOccupant + ".Person.Seat.Row"},
	{"Occupant.Position.SeatPosition.Index", cvedOccupant + ".Person.Seat.Index"},
	{"Occupant.Credentials.Token", cvedOccupant + ".Claim"}, // the occupant data claim
	//	{"Vehicle.Cabin.Seat.Row1.DriverSide.Weight", cvedOccupant + ".Person.Seat.Weight"},
}

// timeSeriesData contains the vehicle data points that are sent as time series, i.e. an array of the last
// timeSeriesSize values read before the crash. The CMA keeps them in a ring buffer, see ringBuffer.
var timeSeriesData = []EmergencyData{
	{"Vehicle.Speed", cvedTimeSeries + ".Speed"},
	{"Vehicle.Acceleration.Longitudinal", cvedTimeSeries + ".Acceleration.Longitudinal"},
	{"Vehicle.AngularVelocity.Roll", cvedTimeSeries + ".AngularVelocity.Roll"},
}

// occupantEntries returns the mapping of the data of occupant number occupant (1..maxOccupants).
func occupantEntries(occupant int) []EmergencyData {
	entries := make([]EmergencyData, len(occupantData))
	for i, d := range occupantData {
		entries[i] = EmergencyData{
			Vehicle: "Occupant" + strconv.Itoa(occupant) + strings.TrimPrefix(d.Vehicle, "Occupant"),
			Cloud:   fmt.Sprintf(d.Cloud, occupant),
		}
	}
	return entries
}

// ringBuffer holds the latest timeSeriesSize values of a data point.
type ringBuffer struct {
	values [timeSeriesSize]string
	next   int    // index that the next value is written to
	count  int    // number of values stored, max timeSeriesSize
	lastTs string // time stamp of the latest value stored
}

// add stores the value. A value with the same time stamp as the latest stored is the same data point read twice,
// and is not stored. An empty time stamp is never regarded as a duplicate. It returns true if the value was stored.
func (r *ringBuffer) add(value string, ts string) bool {
	if ts != "" && r.count > 0 && ts == r.lastTs {
		return false
	}
	r.values[r.next] = value
	r.next = (r.next + 1) % timeSeriesSize
	if r.count < timeSeriesSize {
		r.count++
	}
	r.lastTs = ts
	return true
}

// array returns the stored values, oldest first, as a JSON array of strings, e.g. ["118", "95", "75"]. This is
// the format that the VISSR server expects for an array value in a set request.
func (r *ringBuffer) array() string {
	var sb strings.Builder
	sb.WriteString("[")
	start := (r.next - r.count + timeSeriesSize) % timeSeriesSize
	for i := 0; i < r.count; i++ {
		if i > 0 {
			sb.WriteString(", ")
		}
		quoted, _ := json.Marshal(r.values[(start+i)%timeSeriesSize])
		sb.Write(quoted)
	}
	sb.WriteString("]")
	return sb.String()
}

// dataItem is one data point of a set request.
type dataItem struct {
	Path  string `json:"path"`
	Value string `json:"value"`
}

// snapshot holds the latest data read from the vehicle server.
type snapshot struct {
	values map[string]string      // single value data points, vehicle path -> latest value
	series map[string]*ringBuffer // time series data points, vehicle path -> latest values
}

func newSnapshot() *snapshot {
	s := &snapshot{values: map[string]string{}, series: map[string]*ringBuffer{}}
	for _, d := range timeSeriesData {
		s.series[d.Vehicle] = &ringBuffer{}
	}
	return s
}

// occupants returns the number of occupants, as given by Vehicle.Occupant.Count, limited to [0..maxOccupants].
func (s *snapshot) occupants() int {
	n, err := strconv.Atoi(s.values[occupantCountPath])
	if err != nil || n < 0 {
		return 0
	}
	return min(n, maxOccupants)
}

// criticalMessage returns the data points of the first message. A data point that has not been read is left out.
func (s *snapshot) criticalMessage(messageId string, incidentTime string) []dataItem {
	var items []dataItem
	for _, d := range emergencyData1 {
		switch d.Vehicle {
		case messageIdPath:
			items = append(items, dataItem{d.Cloud, messageId})
		case incidentTimePath:
			if incidentTime != "" {
				items = append(items, dataItem{d.Cloud, incidentTime})
			}
		default:
			if value, ok := s.values[d.Vehicle]; ok {
				items = append(items, dataItem{d.Cloud, value})
			}
		}
	}
	return items
}

// contextMessage returns the data points of the second message: the data of the occupants and the time series.
func (s *snapshot) contextMessage(messageId string) []dataItem {
	items := []dataItem{{emergencyData1[0].Cloud, messageId}}
	for occupant := 1; occupant <= s.occupants(); occupant++ {
		for _, d := range occupantEntries(occupant) {
			if value, ok := s.values[d.Vehicle]; ok {
				items = append(items, dataItem{d.Cloud, value})
			}
		}
	}
	for _, d := range timeSeriesData {
		if ring := s.series[d.Vehicle]; ring.count > 0 {
			items = append(items, dataItem{d.Cloud, ring.array()})
		}
	}
	return items
}

// readPaths returns the vehicle data points that shall be read, given the number of occupants. The time series
// data points are returned last.
func readPaths(occupants int) (valuePaths []string, seriesPaths []string) {
	for _, d := range emergencyData1 {
		if d.Vehicle != messageIdPath && d.Vehicle != incidentTimePath {
			valuePaths = append(valuePaths, d.Vehicle)
		}
	}
	for occupant := 1; occupant <= min(occupants, maxOccupants); occupant++ {
		for _, d := range occupantEntries(occupant) {
			valuePaths = append(valuePaths, d.Vehicle)
		}
	}
	for _, d := range timeSeriesData {
		seriesPaths = append(seriesPaths, d.Vehicle)
	}
	return valuePaths, seriesPaths
}
