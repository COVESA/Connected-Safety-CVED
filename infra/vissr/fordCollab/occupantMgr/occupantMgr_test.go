/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
**/

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/covesa/vissr/utils"
)

func TestMain(m *testing.M) {
	utils.InitLog("occupantMgr-test-log.txt", "./logs", false, "panic")
	os.Exit(m.Run())
}

// fakeStorage is an in-memory state storage that records the order of the writes.
type fakeStorage struct {
	mu       sync.Mutex
	data     map[string]string
	ts       map[string]string
	writes   []string
	failPath string // a Set of this path fails, "*" fails all
}

func newFakeStorage() *fakeStorage {
	return &fakeStorage{data: map[string]string{}, ts: map[string]string{}}
}

func (f *fakeStorage) Set(path string, value string, ts string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failPath == "*" || f.failPath == path {
		return errors.New("fake storage failure")
	}
	f.data[path] = value
	f.ts[path] = ts
	f.writes = append(f.writes, path)
	return nil
}

func (f *fakeStorage) Get(path string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.data[path]
	return v, ok, nil
}

func (f *fakeStorage) value(path string) string {
	v, _, _ := f.Get(path)
	return v
}

func newTestManager() (*manager, *fakeStorage) {
	store := newFakeStorage()
	mgr := newManager(store)
	mgr.now = func() string { return "2026-11-30T10:00:00.000Z" }
	return mgr, store
}

func post(t *testing.T, mgr *manager, body string) (int, map[string]string) {
	t.Helper()
	return postWith(t, mgr, http.MethodPost, "application/json", occupantURLPath, body)
}

func postWith(t *testing.T, mgr *manager, method string, contentType string, path string, body string) (int, map[string]string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	newHTTPServer(":0", mgr).Handler.ServeHTTP(rec, req)
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not a JSON object of strings: %q (%v)", rec.Body.String(), err)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("response Content-Type = %q", ct)
	}
	return rec.Code, resp
}

func setBody(licenseID string, name string, row string, index string) string {
	return fmt.Sprintf(`{"action":"set","licenseId":%q,"name":%q,"seat":[%q,%q],"auth":"tok-%s"}`, licenseID, name, row, index, licenseID)
}

func expectOK(t *testing.T, status int, resp map[string]string, occupant string) {
	t.Helper()
	if status != 200 || resp["status"] != "ok" {
		t.Fatalf("expected ok, got %d %v", status, resp)
	}
	if occupant != "" && resp["occupant"] != occupant {
		t.Fatalf("expected occupant %s, got %v", occupant, resp)
	}
}

func expectError(t *testing.T, status int, resp map[string]string, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus || resp["status"] != "error" || resp["error"] != wantCode || resp["message"] == "" {
		t.Fatalf("expected %d %s, got %d %v", wantStatus, wantCode, status, resp)
	}
}

func TestSetMapsToOccupantTree(t *testing.T) {
	mgr, store := newTestManager()
	status, resp := post(t, mgr, `{"action":"set","licenseId":"D123","name":"Jane Doe","seat":["2","3"],"auth":"abc.def"}`)
	expectOK(t, status, resp, "1")
	want := map[string]string{
		"Occupant1.Identification.LicenseId":    "D123",
		"Occupant1.Identification.Name":         "Jane Doe",
		"Occupant1.Position.SeatPosition.Row":   "2",
		"Occupant1.Position.SeatPosition.Index": "3",
		"Occupant1.Credentials.Token":           "abc.def",
		"Vehicle.Occupant.Count":                "1",
	}
	for path, value := range want {
		if got := store.value(path); got != value {
			t.Errorf("%s = %q, want %q", path, got, value)
		}
	}
	if store.ts["Occupant1.Identification.Name"] != "2026-11-30T10:00:00.000Z" {
		t.Errorf("time stamp not set")
	}
	if len(store.data) != len(want) {
		t.Errorf("unexpected data points written: %v", store.data)
	}
}

func TestOccupantsFillInOrderAndLimit(t *testing.T) {
	mgr, store := newTestManager()
	for i := 1; i <= 5; i++ {
		status, resp := post(t, mgr, setBody("L"+strconv.Itoa(i), "N"+strconv.Itoa(i), "1", strconv.Itoa(i)))
		expectOK(t, status, resp, strconv.Itoa(i))
		if got := store.value(countPath); got != strconv.Itoa(i) {
			t.Errorf("count after %d = %s", i, got)
		}
	}
	if store.value("Occupant5.Identification.Name") != "N5" {
		t.Errorf("occupant 5 not stored")
	}
	before := len(store.writes)
	status, resp := post(t, mgr, setBody("L6", "N6", "2", "1"))
	expectError(t, status, resp, 409, errLimitReached)
	if len(store.writes) != before {
		t.Errorf("a rejected request wrote data")
	}
}

func TestSameLicenseIdUpdatesSlot(t *testing.T) {
	mgr, store := newTestManager()
	expectOKPost := func(body string, occ string) {
		status, resp := post(t, mgr, body)
		expectOK(t, status, resp, occ)
	}
	expectOKPost(setBody("A", "Anna", "1", "1"), "1")
	expectOKPost(setBody("B", "Bo", "1", "2"), "2")
	expectOKPost(setBody("A", "Anna J", "2", "1"), "1") // moved seat, same person
	if store.value("Occupant1.Identification.Name") != "Anna J" || store.value("Occupant1.Position.SeatPosition.Row") != "2" {
		t.Errorf("occupant 1 not updated: %v", store.data)
	}
	if store.value(countPath) != "2" {
		t.Errorf("count = %s, want 2", store.value(countPath))
	}
	expectOKPost(setBody("A", "Anna J", "2", "1"), "1") // identical retry
	if store.value(countPath) != "2" {
		t.Errorf("a retry changed the count")
	}
}

func TestSameSeatOverwritesSlot(t *testing.T) {
	mgr, store := newTestManager()
	status, resp := post(t, mgr, setBody("A", "Anna", "1", "1"))
	expectOK(t, status, resp, "1")
	status, resp = post(t, mgr, setBody("B", "Bo", "1", "1"))
	expectOK(t, status, resp, "1")
	if store.value("Occupant1.Identification.LicenseId") != "B" || store.value(countPath) != "1" {
		t.Errorf("seat not overwritten: %v", store.data)
	}
}

func TestSeatConflictForExistingLicenseId(t *testing.T) {
	mgr, store := newTestManager()
	post(t, mgr, setBody("A", "Anna", "1", "1"))
	post(t, mgr, setBody("B", "Bo", "1", "2"))
	before := len(store.writes)
	status, resp := post(t, mgr, setBody("A", "Anna", "1", "2")) // A moves to B's seat
	expectError(t, status, resp, 409, errSeatConflict)
	if len(store.writes) != before {
		t.Errorf("a rejected request wrote data")
	}
}

func TestSetReplacesWholeRecord(t *testing.T) {
	mgr, store := newTestManager()
	post(t, mgr, `{"action":"set","licenseId":"A","name":"Anna","seat":["1","1"],"auth":"tok"}`)
	status, resp := post(t, mgr, `{"action":"set","licenseId":"A","seat":["1","1"]}`)
	expectOK(t, status, resp, "1")
	if store.value("Occupant1.Identification.Name") != "" || store.value("Occupant1.Credentials.Token") != "" {
		t.Errorf("omitted optional fields must become empty: %v", store.data)
	}
}

func TestResetErasesAndRestartsAtOccupant1(t *testing.T) {
	mgr, store := newTestManager()
	for i := 1; i <= 3; i++ {
		post(t, mgr, setBody("L"+strconv.Itoa(i), "N"+strconv.Itoa(i), "1", strconv.Itoa(i)))
	}
	status, resp := post(t, mgr, `{"action":"reset"}`)
	expectOK(t, status, resp, "")
	if resp["action"] != "reset" {
		t.Errorf("response = %v", resp)
	}
	for i := 1; i <= maxOccupants; i++ {
		if store.value("Occupant"+strconv.Itoa(i)+".Identification.Name") != "" {
			t.Errorf("name of occupant %d not erased", i)
		}
		if store.value("Occupant"+strconv.Itoa(i)+".Identification.LicenseId") != "" {
			t.Errorf("license id of occupant %d not erased", i)
		}
	}
	if store.value(countPath) != "0" {
		t.Errorf("count = %q", store.value(countPath))
	}
	status, resp = post(t, mgr, setBody("X", "Xena", "1", "1"))
	expectOK(t, status, resp, "1")
	if store.value(countPath) != "1" {
		t.Errorf("count after reset and set = %q", store.value(countPath))
	}
	status, resp = post(t, mgr, `{"action":"reset"}`)
	expectOK(t, status, resp, "")
	status, resp = post(t, mgr, `{"action":"reset"}`) // reset with no occupants is not an error
	expectOK(t, status, resp, "")
}

func TestStorageErrors(t *testing.T) {
	mgr, store := newTestManager()
	store.failPath = "*"
	status, resp := post(t, mgr, setBody("A", "Anna", "1", "1"))
	expectError(t, status, resp, 500, errStorage)
	status, resp = post(t, mgr, `{"action":"reset"}`)
	expectError(t, status, resp, 500, errStorage)

	// a failed write of Count must not advance the slot counter
	mgr, store = newTestManager()
	store.failPath = countPath
	status, resp = post(t, mgr, setBody("A", "Anna", "1", "1"))
	expectError(t, status, resp, 500, errStorage)
	store.failPath = ""
	status, resp = post(t, mgr, setBody("B", "Bo", "1", "2"))
	expectOK(t, status, resp, "1")
}

func TestValidation(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"not json", `hello`, 400, errInvalidJSON},
		{"empty body", ``, 400, errInvalidJSON},
		{"json array", `[1]`, 400, errInvalidJSON},
		{"json null", `null`, 400, errInvalidJSON},
		{"trailing data", `{"action":"reset"}{"action":"reset"}`, 400, errInvalidJSON},
		{"no action", `{"licenseId":"A"}`, 400, errMissingField},
		{"action number", `{"action":1}`, 400, errInvalidValue},
		{"unknown action", `{"action":"delete"}`, 400, errUnknownAction},
		{"no licenseId", `{"action":"set","name":"A","seat":["1","1"]}`, 400, errMissingField},
		{"empty licenseId", `{"action":"set","licenseId":"","seat":["1","1"]}`, 400, errInvalidValue},
		{"licenseId number", `{"action":"set","licenseId":5,"seat":["1","1"]}`, 400, errInvalidValue},
		{"licenseId too long", `{"action":"set","licenseId":"` + strings.Repeat("a", 65) + `","seat":["1","1"]}`, 400, errInvalidValue},
		{"name too long", `{"action":"set","licenseId":"A","name":"` + strings.Repeat("a", 129) + `","seat":["1","1"]}`, 400, errInvalidValue},
		{"name null", `{"action":"set","licenseId":"A","name":null,"seat":["1","1"]}`, 400, errInvalidValue},
		{"auth number", `{"action":"set","licenseId":"A","auth":1,"seat":["1","1"]}`, 400, errInvalidValue},
		{"auth too long", `{"action":"set","licenseId":"A","auth":"` + strings.Repeat("a", 2049) + `","seat":["1","1"]}`, 400, errInvalidValue},
		{"no seat", `{"action":"set","licenseId":"A"}`, 400, errMissingField},
		{"seat string", `{"action":"set","licenseId":"A","seat":"1,1"}`, 400, errInvalidValue},
		{"seat one element", `{"action":"set","licenseId":"A","seat":["1"]}`, 400, errInvalidValue},
		{"seat three elements", `{"action":"set","licenseId":"A","seat":["1","1","1"]}`, 400, errInvalidValue},
		{"seat numbers", `{"action":"set","licenseId":"A","seat":[1,1]}`, 400, errInvalidValue},
		{"seat zero", `{"action":"set","licenseId":"A","seat":["0","1"]}`, 400, errInvalidValue},
		{"seat leading zero", `{"action":"set","licenseId":"A","seat":["01","1"]}`, 400, errInvalidValue},
		{"seat space", `{"action":"set","licenseId":"A","seat":[" 1","1"]}`, 400, errInvalidValue},
		{"seat negative", `{"action":"set","licenseId":"A","seat":["1","-1"]}`, 400, errInvalidValue},
		{"seat float", `{"action":"set","licenseId":"A","seat":["1.0","1"]}`, 400, errInvalidValue},
		{"seat too large", `{"action":"set","licenseId":"A","seat":["1","256"]}`, 400, errInvalidValue},
		{"seat empty", `{"action":"set","licenseId":"A","seat":["","1"]}`, 400, errInvalidValue},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr, store := newTestManager()
			status, resp := post(t, mgr, tc.body)
			expectError(t, status, resp, tc.status, tc.code)
			if len(store.writes) != 0 {
				t.Errorf("a rejected request wrote data: %v", store.writes)
			}
		})
	}
}

func TestAcceptedEdgeCases(t *testing.T) {
	bodies := []string{
		`{"action":"set","licenseId":"A","seat":["1","1"],"extra":"ignored","more":[1,2],"obj":{"a":1}}`,
		`{"action":"set","licenseId":"A","name":"Åse Ørsted \"Ö\" 山田","seat":["255","255"],"auth":""}`,
		`{"action":"reset","extra":"ignored"}`,
	}
	for _, body := range bodies {
		mgr, _ := newTestManager()
		status, resp := post(t, mgr, body)
		expectOK(t, status, resp, "")
	}
}

func TestUnicodeNameStoredAsIs(t *testing.T) {
	mgr, store := newTestManager()
	post(t, mgr, `{"action":"set","licenseId":"A","name":"Åse \"Ö\" 山田","seat":["1","1"]}`)
	if got := store.value("Occupant1.Identification.Name"); got != `Åse "Ö" 山田` {
		t.Errorf("name = %q", got)
	}
}

func TestHTTPProtocolErrors(t *testing.T) {
	mgr, _ := newTestManager()
	status, resp := postWith(t, mgr, http.MethodGet, "", occupantURLPath, "")
	expectError(t, status, resp, 405, errMethodNotAllowed)
	status, resp = postWith(t, mgr, http.MethodPost, "text/plain", occupantURLPath, `{"action":"reset"}`)
	expectError(t, status, resp, 415, errUnsupportedMedia)
	status, resp = postWith(t, mgr, http.MethodPost, "", occupantURLPath, `{"action":"reset"}`)
	expectError(t, status, resp, 415, errUnsupportedMedia)
	status, resp = postWith(t, mgr, http.MethodPost, "application/json; charset=utf-8", occupantURLPath, `{"action":"reset"}`)
	expectOK(t, status, resp, "")
	status, resp = postWith(t, mgr, http.MethodPost, "application/json", "/other", `{"action":"reset"}`)
	expectError(t, status, resp, 404, errNotFound)
	big := `{"action":"set","licenseId":"A","seat":["1","1"],"pad":"` + strings.Repeat("a", maxBodyBytes) + `"}`
	status, resp = post(t, mgr, big)
	expectError(t, status, resp, 413, errBodyTooLarge)

	req := httptest.NewRequest(http.MethodPut, occupantURLPath, nil)
	rec := httptest.NewRecorder()
	newHTTPServer(":0", mgr).Handler.ServeHTTP(rec, req)
	if rec.Header().Get("Allow") != "POST" {
		t.Errorf("Allow header = %q", rec.Header().Get("Allow"))
	}
}

func TestConcurrentSetsGetDistinctSlots(t *testing.T) {
	mgr, _ := newTestManager()
	var wg sync.WaitGroup
	results := make(chan string, 10)
	for i := 1; i <= 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, occupantURLPath, strings.NewReader(setBody("L"+strconv.Itoa(i), "N", "1", strconv.Itoa(i))))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			newHTTPServer(":0", mgr).Handler.ServeHTTP(rec, req)
			var resp map[string]string
			json.Unmarshal(rec.Body.Bytes(), &resp)
			if rec.Code == 200 {
				results <- resp["occupant"]
			}
		}(i)
	}
	wg.Wait()
	close(results)
	seen := map[string]bool{}
	for occ := range results {
		if seen[occ] {
			t.Errorf("occupant %s assigned twice", occ)
		}
		seen[occ] = true
	}
	if len(seen) != maxOccupants {
		t.Errorf("%d occupants stored, want %d", len(seen), maxOccupants)
	}
}

func TestRestore(t *testing.T) {
	mgr, store := newTestManager()
	post(t, mgr, setBody("A", "Anna", "1", "1"))
	post(t, mgr, setBody("B", "Bo", "1", "2"))

	restarted := newManager(store) // same storage, new process
	restarted.now = mgr.now
	restarted.restore()
	if restarted.count != 2 {
		t.Fatalf("restored count = %d", restarted.count)
	}
	status, resp := postTo(t, restarted, setBody("B", "Bo B", "1", "2"))
	expectOK(t, status, resp, "2")
	status, resp = postTo(t, restarted, setBody("C", "Cy", "2", "1"))
	expectOK(t, status, resp, "3")
}

func postTo(t *testing.T, mgr *manager, body string) (int, map[string]string) {
	t.Helper()
	return post(t, mgr, body)
}

func TestRestoreWithoutData(t *testing.T) {
	store := newFakeStorage()
	mgr := newManager(store)
	mgr.restore() // nothing in the storage
	if mgr.count != 0 || len(store.writes) != 0 {
		t.Errorf("count=%d writes=%v", mgr.count, store.writes)
	}

	store = newFakeStorage() // count says 2, but occupant 2 is missing
	store.data[countPath] = "2"
	for _, d := range occupantData {
		store.data[treePath(1, d.Vehicle)] = "x"
	}
	mgr = newManager(store)
	mgr.restore()
	if mgr.count != 0 || store.data[countPath] != "0" {
		t.Errorf("count=%d storedCount=%s", mgr.count, store.data[countPath])
	}

	store = newFakeStorage()
	store.data[countPath] = "garbage"
	mgr = newManager(store)
	mgr.restore()
	if mgr.count != 0 || store.data[countPath] != "0" {
		t.Errorf("count=%d storedCount=%s", mgr.count, store.data[countPath])
	}
}

func TestTreePath(t *testing.T) {
	cases := map[string]string{
		"Occupant.Identification.Name": "Occupant4.Identification.Name",
		"Occupant.Credentials.Token":   "Occupant4.Credentials.Token",
	}
	for in, want := range cases {
		if got := treePath(4, in); got != want {
			t.Errorf("treePath(4, %s) = %s, want %s", in, got, want)
		}
	}
}

func TestValidSeatNumber(t *testing.T) {
	for _, s := range []string{"1", "9", "10", "99", "100", "255"} {
		if !validSeatNumber(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []string{"", "0", "00", "01", "256", "999", "1000", "-1", "+1", "1.0", "a", " 1", "1 ", "١"} {
		if validSeatNumber(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestMarshalDatapoint(t *testing.T) {
	data, err := marshalDatapoint(`a"b\c`+"\n", "2026-11-30T10:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	value, err := unmarshalDatapoint(data)
	if err != nil || value != `a"b\c`+"\n" {
		t.Errorf("round trip failed: %q %v", value, err)
	}
	var dp map[string]string
	json.Unmarshal(data, &dp)
	if len(dp) != 2 || dp["ts"] != "2026-11-30T10:00:00.000Z" {
		t.Errorf("data point = %s", data)
	}
}

// fakeMemcached implements the part of the memcached text protocol that the client uses (version, set, get, gets).
type fakeMemcached struct {
	listener net.Listener
	mu       sync.Mutex
	items    map[string][]byte
}

func startFakeMemcached(t *testing.T) *fakeMemcached {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeMemcached{listener: l, items: map[string][]byte{}}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	t.Cleanup(func() { l.Close() })
	return f
}

func (f *fakeMemcached) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "version":
			fmt.Fprint(conn, "VERSION 1.6.0\r\n")
		case "set":
			size, _ := strconv.Atoi(fields[4])
			buf := make([]byte, size+2)
			if _, err := io.ReadFull(r, buf); err != nil {
				return
			}
			f.mu.Lock()
			f.items[fields[1]] = buf[:size]
			f.mu.Unlock()
			fmt.Fprint(conn, "STORED\r\n")
		case "get", "gets":
			f.mu.Lock()
			for _, key := range fields[1:] {
				if v, ok := f.items[key]; ok {
					if fields[0] == "gets" {
						fmt.Fprintf(conn, "VALUE %s 0 %d 1\r\n%s\r\n", key, len(v), v)
					} else {
						fmt.Fprintf(conn, "VALUE %s 0 %d\r\n%s\r\n", key, len(v), v)
					}
				}
			}
			f.mu.Unlock()
			fmt.Fprint(conn, "END\r\n")
		default:
			fmt.Fprint(conn, "ERROR\r\n")
		}
	}
}

func TestMemcacheStorage(t *testing.T) {
	fake := startFakeMemcached(t)
	store, err := newMemcacheStorage(fake.listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get("Occupant1.Identification.Name"); found || err != nil {
		t.Errorf("miss expected, found=%t err=%v", found, err)
	}
	if err := store.Set("Occupant1.Identification.Name", `Jane "J" Doe`, "2026-11-30T10:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	if got := string(fake.items["Occupant1.Identification.Name"]); got != `{"ts":"2026-11-30T10:00:00.000Z","value":"Jane \"J\" Doe"}` {
		t.Errorf("stored item = %s", got)
	}
	value, found, err := store.Get("Occupant1.Identification.Name")
	if err != nil || !found || value != `Jane "J" Doe` {
		t.Errorf("get = %q %t %v", value, found, err)
	}
	// the VISSR server returns the stored item as is, so it must be what the VISS get response is built from
	var dp struct{ Value, Ts string }
	json.Unmarshal(fake.items["Occupant1.Identification.Name"], &dp)
	if dp.Value == "" || dp.Ts == "" {
		t.Errorf("stored item lacks value or ts")
	}
}

func TestEndToEndWithMemcache(t *testing.T) {
	fake := startFakeMemcached(t)
	store, err := newMemcacheStorage(fake.listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	mgr := newManager(store)
	mgr.restore()
	server := httptest.NewServer(newHTTPServer(":0", mgr).Handler)
	defer server.Close()
	do := func(body string) map[string]string {
		resp, err := http.Post(server.URL+occupantURLPath, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]string
		json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	if out := do(setBody("D1", "Jane", "1", "1")); out["occupant"] != "1" {
		t.Errorf("response = %v", out)
	}
	if out := do(setBody("D2", "John", "2", "2")); out["occupant"] != "2" {
		t.Errorf("response = %v", out)
	}
	if _, ok := fake.items["Occupant2.Position.SeatPosition.Row"]; !ok {
		t.Errorf("occupant 2 not in memcache: %v", fake.items)
	}
	if string(fake.items[countPath]) == "" {
		t.Errorf("count not in memcache")
	}
	do(`{"action":"reset"}`)
	value, _, _ := store.Get("Occupant1.Identification.Name")
	count, _, _ := store.Get(countPath)
	if value != "" || count != "0" {
		t.Errorf("after reset name=%q count=%q", value, count)
	}
	// a restart of the manager finds an empty state
	again := newManager(store)
	again.restore()
	if again.count != 0 {
		t.Errorf("count after restart = %d", again.count)
	}
}

// TestMappedPathsExistInTheOccupantTree checks the data points that the manager writes against the Occupant tree
// that the vehicle server loads, so that a renamed or removed node is found by the tests.
func TestMappedPathsExistInTheOccupantTree(t *testing.T) {
	files, _ := filepath.Glob("../forest/OccupantSpecification*.binary")
	if len(files) != 1 {
		t.Skip("no Occupant tree found in ../forest")
	}
	root := utils.VSSReadTree(files[0])
	if root == nil {
		t.Fatalf("could not read %s", files[0])
	}
	for slot := 1; slot <= maxOccupants; slot++ {
		root.Name = "Occupant" + strconv.Itoa(slot)
		for _, d := range occupantData {
			_, matches := utils.VSSsearchNodes(treePath(slot, d.Vehicle), root, 10, true, true, 0, nil, nil)
			if matches != 1 {
				t.Errorf("%s is not a leaf node in %s", treePath(slot, d.Vehicle), files[0])
			}
		}
		for _, path := range resetData {
			if _, matches := utils.VSSsearchNodes(treePath(slot, path), root, 10, true, true, 0, nil, nil); matches != 1 {
				t.Errorf("%s (reset) is not a leaf node in %s", treePath(slot, path), files[0])
			}
		}
	}
}
