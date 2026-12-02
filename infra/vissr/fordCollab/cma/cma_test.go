/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
**/

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/covesa/vissr/utils"
	"github.com/gorilla/websocket"
)

func TestMain(m *testing.M) {
	utils.InitLog("cma-test-log.txt", "./logs", false, "panic")
	retryDelay = time.Millisecond
	os.Exit(m.Run())
}

func TestRingBuffer(t *testing.T) {
	var r ringBuffer
	if got := r.array(); got != "[]" {
		t.Errorf("empty = %s", got)
	}
	r.add("1", "t1")
	if got := r.array(); got != `["1"]` {
		t.Errorf("one = %s", got)
	}
	r.add("2", "t2")
	r.add("3", "t3")
	if got := r.array(); got != `["1", "2", "3"]` {
		t.Errorf("three = %s", got)
	}
	r.add("4", "t4")
	if got := r.array(); got != `["2", "3", "4"]` {
		t.Errorf("wrapped once = %s", got)
	}
	for i := 5; i <= 10; i++ {
		r.add(strconv.Itoa(i), "t"+strconv.Itoa(i))
	}
	if got := r.array(); got != `["8", "9", "10"]` {
		t.Errorf("wrapped many = %s", got)
	}
}

func TestRingBufferIgnoresRepeatedTimestamp(t *testing.T) {
	var r ringBuffer
	if !r.add("118", "t1") {
		t.Fatal("first value must be stored")
	}
	if r.add("118", "t1") {
		t.Error("the same data point read twice must not be stored twice")
	}
	r.add("95", "t2")
	r.add("95", "t2")
	r.add("75", "t3")
	if got := r.array(); got != `["118", "95", "75"]` {
		t.Errorf("array = %s", got)
	}
	// without a time stamp every value is stored
	var n ringBuffer
	n.add("1", "")
	n.add("1", "")
	if got := n.array(); got != `["1", "1"]` {
		t.Errorf("no time stamp = %s", got)
	}
}

func TestRingBufferEscapesValues(t *testing.T) {
	var r ringBuffer
	r.add(`a"b`, "t1")
	var out []string
	if err := json.Unmarshal([]byte(r.array()), &out); err != nil || len(out) != 1 || out[0] != `a"b` {
		t.Errorf("array = %s, %v", r.array(), err)
	}
}

func TestOccupantEntries(t *testing.T) {
	entries := occupantEntries(3)
	want := map[string]string{
		"Occupant3.Identification.LicenseId":    "CVED.AutomatedCrashNotification.CrashIncident.Occupants.Occupant3.CrashPersonRole.Person.DriverLicense.DriverLicenseID",
		"Occupant3.Identification.Name":         "CVED.AutomatedCrashNotification.CrashIncident.Occupants.Occupant3.CrashPersonRole.Person.PersonFullName",
		"Occupant3.Position.SeatPosition.Row":   "CVED.AutomatedCrashNotification.CrashIncident.Occupants.Occupant3.CrashPersonRole.Person.Seat.Row",
		"Occupant3.Position.SeatPosition.Index": "CVED.AutomatedCrashNotification.CrashIncident.Occupants.Occupant3.CrashPersonRole.Person.Seat.Index",
		"Occupant3.Credentials.Token":           "CVED.AutomatedCrashNotification.CrashIncident.Occupants.Occupant3.CrashPersonRole.Claim",
	}
	if len(entries) != len(want) {
		t.Fatalf("%d entries, want %d", len(entries), len(want))
	}
	for _, e := range entries {
		if want[e.Vehicle] != e.Cloud {
			t.Errorf("%s -> %s, want %s", e.Vehicle, e.Cloud, want[e.Vehicle])
		}
	}
	// the table itself must not have been modified
	if occupantData[0].Vehicle != "Occupant.Identification.LicenseId" {
		t.Errorf("occupantData was modified: %v", occupantData[0])
	}
}

func filled(occupants int) *snapshot {
	s := newSnapshot()
	s.values["Vehicle.CurrentLocation.Latitude"] = "56.02"
	s.values["Vehicle.CurrentLocation.Longitude"] = "12.60"
	s.values["Vehicle.VehicleIdentification.LicensePlate"] = "EJ16968"
	s.values["Vehicle.VehicleIdentification.VIN"] = "1FA6P8CF0H1234567"
	s.values[occupantCountPath] = strconv.Itoa(occupants)
	for i := 1; i <= maxOccupants; i++ {
		for _, e := range occupantEntries(i) {
			s.values[e.Vehicle] = "v-" + e.Vehicle
		}
	}
	return s
}

func byPath(items []dataItem) map[string]string {
	m := map[string]string{}
	for _, it := range items {
		m[it.Path] = it.Value
	}
	return m
}

func TestCriticalMessage(t *testing.T) {
	s := filled(2)
	items := s.criticalMessage("42", "2020-04-15T13:37:15Z")
	m := byPath(items)
	want := map[string]string{
		cvedIncident + ".IncidentID":                            "42",
		cvedIncident + ".Location.Latitude":                     "56.02",
		cvedIncident + ".Location.Longitude":                    "12.60",
		cvedIncident + ".CrashVehicle.Registration.PlateNumber": "EJ16968",
		cvedIncident + ".CrashVehicle.VIN":                      "1FA6P8CF0H1234567",
		cvedIncident + ".Occupants.NumOfOccupants":              "2",
		cvedIncident + ".IncidentDateTime":                      "2020-04-15T13:37:15Z",
	}
	if len(m) != len(want) || len(items) != len(want) {
		t.Errorf("got %d items %v, want %d", len(items), m, len(want))
	}
	for p, v := range want {
		if m[p] != v {
			t.Errorf("%s = %q, want %q", p, m[p], v)
		}
	}
	if items[0].Path != cvedIncident+".IncidentID" {
		t.Errorf("IncidentID must be the first data point, got %s", items[0].Path)
	}
}

func TestCriticalMessageLeavesOutUnreadData(t *testing.T) {
	s := newSnapshot()
	items := s.criticalMessage("42", "")
	if len(items) != 1 || items[0].Value != "42" {
		t.Errorf("items = %v", items)
	}
}

func TestContextMessageHasOnlyThePresentOccupants(t *testing.T) {
	s := filled(2)
	for _, d := range timeSeriesData {
		s.series[d.Vehicle].add("1", "t1")
		s.series[d.Vehicle].add("2", "t2")
		s.series[d.Vehicle].add("3", "t3")
	}
	m := byPath(s.contextMessage("42"))
	for occupant := 1; occupant <= maxOccupants; occupant++ {
		prefix := cvedIncident + ".Occupants.Occupant" + strconv.Itoa(occupant) + "."
		present := false
		for p := range m {
			if strings.HasPrefix(p, prefix) {
				present = true
			}
		}
		if present != (occupant <= 2) {
			t.Errorf("occupant %d present=%t, with 2 occupants", occupant, present)
		}
	}
	if m[cvedIncident+".IncidentID"] != "42" {
		t.Errorf("IncidentID = %q", m[cvedIncident+".IncidentID"])
	}
	for _, p := range []string{".Speed", ".Acceleration.Longitudinal", ".AngularVelocity.Roll"} {
		if got := m[cvedTimeSeries+p]; got != `["1", "2", "3"]` {
			t.Errorf("%s = %q", p, got)
		}
	}
	if got := m[cvedIncident+".Occupants.Occupant2.CrashPersonRole.Claim"]; got != "v-Occupant2.Credentials.Token" {
		t.Errorf("occupant 2 claim = %q", got)
	}
}

func TestOccupantCountIsLimited(t *testing.T) {
	cases := map[string]int{"": 0, "x": 0, "-1": 0, "0": 0, "3": 3, "5": 5, "6": 5, "100": 5}
	for in, want := range cases {
		s := newSnapshot()
		if in != "" {
			s.values[occupantCountPath] = in
		}
		if got := s.occupants(); got != want {
			t.Errorf("count %q -> %d, want %d", in, got, want)
		}
	}
}

func TestContextMessageWithoutTimeSeries(t *testing.T) {
	m := byPath(filled(1).contextMessage("1"))
	for p := range m {
		if strings.HasPrefix(p, cvedTimeSeries) {
			t.Errorf("time series without data was sent: %s", p)
		}
	}
}

func TestReadPaths(t *testing.T) {
	values, series := readPaths(1)
	has := func(list []string, p string) bool {
		for _, v := range list {
			if v == p {
				return true
			}
		}
		return false
	}
	if !has(values, "Occupant1.Identification.Name") || has(values, "Occupant2.Identification.Name") {
		t.Errorf("one occupant: %v", values)
	}
	if has(values, messageIdPath) || has(values, incidentTimePath) {
		t.Errorf("values set by the CMA must not be read: %v", values)
	}
	if len(series) != 3 {
		t.Errorf("series = %v", series)
	}
	values, _ = readPaths(0)
	for _, p := range values {
		if strings.HasPrefix(p, "Occupant") && p != occupantCountPath {
			t.Errorf("no occupants, but %s is read", p)
		}
	}
	values, _ = readPaths(9)
	if !has(values, "Occupant5.Credentials.Token") || has(values, "Occupant6.Credentials.Token") {
		t.Errorf("limit: %v", values)
	}
}

func TestDpFromMap(t *testing.T) {
	good := map[string]interface{}{"data": map[string]interface{}{"dp": map[string]interface{}{"value": "5", "ts": "T"}}}
	if dp := dpFromMap(good); !dp.Found || dp.Value != "5" || dp.Ts != "T" {
		t.Errorf("dp = %+v", dp)
	}
	bad := []map[string]interface{}{
		{},
		{"data": "x"},
		{"data": map[string]interface{}{}},
		{"data": map[string]interface{}{"dp": map[string]interface{}{"value": 5.0}}},
		{"data": map[string]interface{}{"dp": map[string]interface{}{"value": utils.InlineErrorDataNotAvailable, "ts": "T"}}},
	}
	for i, b := range bad {
		if dp := dpFromMap(b); dp.Found {
			t.Errorf("case %d must not be found: %+v", i, dp)
		}
	}
}

// fakeVehicle returns the values of the data points in a snapshot, one at a time.
type fakeVehicle struct {
	mu     sync.Mutex
	values map[string][]dataPoint // the next value is taken from the front, the last one is repeated
	reads  map[string]int
}

func (f *fakeVehicle) read(path string) (dataPoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads[path]++
	list := f.values[path]
	if len(list) == 0 {
		return dataPoint{}, nil
	}
	dp := list[0]
	if len(list) > 1 {
		f.values[path] = list[1:]
	}
	return dp, nil
}

func dps(values ...string) []dataPoint {
	out := make([]dataPoint, len(values))
	for i, v := range values {
		out[i] = dataPoint{Value: v, Ts: "t" + strconv.Itoa(i), Found: true}
	}
	return out
}

func TestPollBuildsTimeSeriesFromReads(t *testing.T) {
	v := &fakeVehicle{values: map[string][]dataPoint{
		occupantCountPath:                   dps("1"),
		"Occupant1.Identification.Name":     dps("Anna"),
		"Vehicle.Speed":                     dps("120", "118", "95", "75"),
		"Vehicle.Acceleration.Longitudinal": dps("0.5", "-1.5", "-3.5", "-7.5"),
		"Vehicle.AngularVelocity.Roll":      dps("0", "0", "0.5", "2.5"),
	}, reads: map[string]int{}}
	s := newSnapshot()
	for i := 0; i < 4; i++ {
		if err := s.poll(v.read); err != nil {
			t.Fatal(err)
		}
	}
	m := byPath(s.contextMessage("1"))
	if got := m[cvedTimeSeries+".Speed"]; got != `["118", "95", "75"]` {
		t.Errorf("speed = %s", got)
	}
	if got := m[cvedTimeSeries+".Acceleration.Longitudinal"]; got != `["-1.5", "-3.5", "-7.5"]` {
		t.Errorf("acceleration = %s", got)
	}
	if got := m[cvedTimeSeries+".AngularVelocity.Roll"]; got != `["0", "0.5", "2.5"]` {
		t.Errorf("roll = %s", got)
	}
	if got := m[cvedIncident+".Occupants.Occupant1.CrashPersonRole.Person.PersonFullName"]; got != "Anna" {
		t.Errorf("name = %q", got)
	}
	if v.reads["Occupant2.Identification.Name"] != 0 {
		t.Errorf("occupant 2 was read with one occupant")
	}
}

func TestPollKeepsAnOccupantCountThatStopsBeingAvailable(t *testing.T) {
	v := &fakeVehicle{values: map[string][]dataPoint{occupantCountPath: {{Value: "2", Ts: "t", Found: true}, {}}}, reads: map[string]int{}}
	s := newSnapshot()
	s.poll(v.read)
	s.values["Occupant2.Identification.Name"] = "Bo"
	s.poll(v.read) // the second read finds nothing
	if s.occupants() != 2 {
		t.Errorf("occupants = %d", s.occupants())
	}
}

// --- tests against the real trees ---

// treeFile finds a binary tree in the forest of the vehicle or the cloud server.
func treeFile(t *testing.T, dirs []string, pattern string) string {
	t.Helper()
	for _, dir := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		if len(matches) == 1 {
			return matches[0]
		}
	}
	t.Skipf("no tree %s found", pattern)
	return ""
}

func searchPath(root *utils.Node_t, path string) *utils.Node_t {
	data, matches := utils.VSSsearchNodes(path, root, 10, true, true, 0, nil, nil)
	if matches != 1 {
		return nil
	}
	return data[0].NodeHandle
}

func TestCvedPathsExistInTheCvedTree(t *testing.T) {
	file := treeFile(t, []string{"../../cloud/forest", "../forest"}, "CVED_Specificationv*.binary")
	root := utils.VSSReadTree(file)
	if root == nil {
		t.Fatalf("could not read %s", file)
	}
	root.Name = "CVED"
	var paths []string
	for _, d := range emergencyData1 {
		paths = append(paths, d.Cloud)
	}
	for occupant := 1; occupant <= maxOccupants; occupant++ {
		for _, d := range occupantEntries(occupant) {
			paths = append(paths, d.Cloud)
		}
	}
	for _, d := range timeSeriesData {
		paths = append(paths, d.Cloud)
	}
	for _, p := range paths {
		node := searchPath(root, p)
		if node == nil {
			t.Errorf("%s is not in the CVED tree %s", p, file)
			continue
		}
		// the cloud server only accepts a set of a writable node
		if !utils.IsWritableType(utils.VSSgetType(node)) {
			t.Errorf("%s is not writable (type %s)", p, utils.NodetypeToString(utils.VSSgetType(node)))
		}
	}
	for _, d := range timeSeriesData {
		node := searchPath(root, d.Cloud)
		if node != nil && utils.VSSgetDatatype(node) != "float[]" {
			t.Errorf("%s has datatype %s, a time series must be an array", d.Cloud, utils.VSSgetDatatype(node))
		}
	}
}

func TestVehiclePathsExistInTheVehicleTrees(t *testing.T) {
	vss := utils.VSSReadTree(treeFile(t, []string{"../forest"}, "VehicleSignalSpecificationv*.binary"))
	occ := utils.VSSReadTree(treeFile(t, []string{"../forest"}, "OccupantSpecification*.binary"))
	if vss == nil || occ == nil {
		t.Fatal("could not read the trees")
	}
	vss.Name = "Vehicle"
	values, series := readPaths(maxOccupants)
	for _, p := range append(values, series...) {
		var root *utils.Node_t
		path := p
		if strings.HasPrefix(p, "Vehicle.") {
			root = vss
		} else {
			root = occ
			i := strings.Index(p, ".")
			occ.Name = p[:i] // Occupant1..Occupant5 are the same tree
		}
		if searchPath(root, path) == nil {
			t.Errorf("%s is not in the vehicle trees", p)
		}
	}
	for _, p := range []string{"Vehicle.Safety.Airbag.IsReleased"} {
		if searchPath(vss, p) == nil {
			t.Errorf("%s is not in the vehicle tree", p)
		}
	}
}

// --- the whole CMA against a fake vehicle server and a fake cloud server ---

var upgrader = websocket.Upgrader{Subprotocols: []string{"VISSv2"}, CheckOrigin: func(*http.Request) bool { return true }}

// fakeVehicleServer is a VISS websocket server that answers get requests from a table, and sends an airbag event
// after it has seen airbagAfterReads get requests.
type fakeVehicleServer struct {
	mu              sync.Mutex
	values          map[string][]dataPoint
	reads           int
	airbagAfterRead int
	airbagTs        string
}

func (f *fakeVehicleServer) handler(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var req map[string]interface{}
		json.Unmarshal(msg, &req)
		switch req["action"] {
		case "subscribe":
			conn.WriteMessage(websocket.TextMessage, []byte(`{"action":"subscribe","requestId":"233","subscriptionId":"1","ts":"x"}`))
			go f.sendAirbagEvent(conn)
		case "get":
			path, _ := req["path"].(string)
			f.mu.Lock()
			f.reads++
			list := f.values[path]
			var dp dataPoint
			if len(list) > 0 {
				dp = list[0]
				if len(list) > 1 {
					f.values[path] = list[1:]
				}
			}
			f.mu.Unlock()
			if !dp.Found {
				conn.WriteMessage(websocket.TextMessage, []byte(`{"action":"get","requestId":"123","error":{"number":"404","reason":"unavailable_data"}}`))
				continue
			}
			resp, _ := json.Marshal(map[string]interface{}{"action": "get", "requestId": "123",
				"data": map[string]interface{}{"path": path, "dp": map[string]string{"value": dp.Value, "ts": dp.Ts}}})
			conn.WriteMessage(websocket.TextMessage, resp)
		}
	}
}

func (f *fakeVehicleServer) sendAirbagEvent(conn *websocket.Conn) {
	for {
		time.Sleep(5 * time.Millisecond)
		f.mu.Lock()
		ready := f.reads >= f.airbagAfterRead
		f.mu.Unlock()
		if ready {
			event, _ := json.Marshal(map[string]interface{}{"action": "subscription", "subscriptionId": "1",
				"data": map[string]interface{}{"path": "Vehicle.Safety.Airbag.IsReleased", "dp": map[string]string{"value": "true", "ts": f.airbagTs}}})
			conn.WriteMessage(websocket.TextMessage, event)
			return
		}
	}
}

type cloudRequests struct {
	mu       sync.Mutex
	bodies   [][]dataItem
	failures int // the first requests fail with this many 503
}

func (c *cloudRequests) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failures > 0 {
		c.failures--
		w.WriteHeader(503)
		return
	}
	var req struct {
		Data []dataItem `json:"data"`
	}
	if err := json.Unmarshal(body, &req); err != nil || r.Method != "POST" || r.URL.Path != "/" {
		w.WriteHeader(400)
		return
	}
	c.bodies = append(c.bodies, req.Data)
	w.Write([]byte(`{"action":"set","ts":"x"}`))
}

func startCMA(t *testing.T, vehicle *fakeVehicleServer, cloud *cloudRequests) (messageErr error) {
	t.Helper()
	vs := httptest.NewServer(http.HandlerFunc(vehicle.handler))
	defer vs.Close()
	cs := httptest.NewServer(http.HandlerFunc(cloud.handler))
	defer cs.Close()
	u, _ := url.Parse(vs.URL)
	oldAddr, oldCloud, oldPoll := *ADDR, CLOUD_URL, pollInterval
	*ADDR, CLOUD_URL, pollInterval = u.Host, cs.URL, 5*time.Millisecond
	defer func() { *ADDR, CLOUD_URL, pollInterval = oldAddr, oldCloud, oldPoll }()
	done := make(chan error, 1)
	go func() { done <- run("4711") }()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the CMA did not finish")
	}
	return nil
}

func TestCrashIsReportedInTwoMessages(t *testing.T) {
	vehicle := &fakeVehicleServer{airbagAfterRead: 60, airbagTs: "2020-04-15T13:37:15.000Z", values: map[string][]dataPoint{
		"Vehicle.CurrentLocation.Latitude":           dps("56.02"),
		"Vehicle.CurrentLocation.Longitude":          dps("12.60"),
		"Vehicle.VehicleIdentification.LicensePlate": dps("EJ16968"),
		"Vehicle.VehicleIdentification.VIN":          dps("1FA6P8CF0H1234567"),
		occupantCountPath:                            dps("2"),
		"Occupant1.Identification.Name":              dps("Anna"),
		"Occupant1.Position.SeatPosition.Row":        dps("1"),
		"Occupant2.Identification.Name":              dps("Bo"),
		"Occupant3.Identification.Name":              dps("Not present"),
		"Vehicle.Speed":                              dps("120", "118", "95", "75"),
		"Vehicle.Acceleration.Longitudinal":          dps("0.5", "-1.5", "-3.5", "-7.5"),
		"Vehicle.AngularVelocity.Roll":               dps("0", "0", "0.5", "2.5"),
	}}
	cloud := &cloudRequests{}
	if err := startCMA(t, vehicle, cloud); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(cloud.bodies) != 2 {
		t.Fatalf("%d messages sent, want 2", len(cloud.bodies))
	}
	critical, context := byPath(cloud.bodies[0]), byPath(cloud.bodies[1])
	if critical[cvedIncident+".IncidentID"] != "4711" || context[cvedIncident+".IncidentID"] != "4711" {
		t.Errorf("IncidentID: %q / %q", critical[cvedIncident+".IncidentID"], context[cvedIncident+".IncidentID"])
	}
	if critical[cvedIncident+".IncidentDateTime"] != "2020-04-15T13:37:15.000Z" {
		t.Errorf("IncidentDateTime = %q", critical[cvedIncident+".IncidentDateTime"])
	}
	if critical[cvedIncident+".Occupants.NumOfOccupants"] != "2" || critical[cvedIncident+".Location.Latitude"] != "56.02" {
		t.Errorf("critical = %v", critical)
	}
	if context[cvedIncident+".Occupants.Occupant1.CrashPersonRole.Person.PersonFullName"] != "Anna" ||
		context[cvedIncident+".Occupants.Occupant2.CrashPersonRole.Person.PersonFullName"] != "Bo" {
		t.Errorf("occupants missing: %v", context)
	}
	if _, ok := context[cvedIncident+".Occupants.Occupant3.CrashPersonRole.Person.PersonFullName"]; ok {
		t.Errorf("a third occupant was reported with two occupants")
	}
	if got := context[cvedTimeSeries+".Speed"]; got != `["118", "95", "75"]` {
		t.Errorf("speed time series = %s", got)
	}
	if got := context[cvedTimeSeries+".AngularVelocity.Roll"]; got != `["0", "0.5", "2.5"]` {
		t.Errorf("roll time series = %s", got)
	}
}

func TestCloudFailuresAreRetried(t *testing.T) {
	vehicle := &fakeVehicleServer{airbagAfterRead: 5, airbagTs: "T", values: map[string][]dataPoint{}}
	cloud := &cloudRequests{failures: 2}
	if err := startCMA(t, vehicle, cloud); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if len(cloud.bodies) != 2 {
		t.Errorf("%d messages arrived, want 2", len(cloud.bodies))
	}
}

func TestCloudDownIsReported(t *testing.T) {
	vehicle := &fakeVehicleServer{airbagAfterRead: 5, airbagTs: "T", values: map[string][]dataPoint{}}
	cloud := &cloudRequests{failures: 1000}
	if err := startCMA(t, vehicle, cloud); err == nil {
		t.Error("a failed report must be an error, the CMA must not exit with success")
	}
}
