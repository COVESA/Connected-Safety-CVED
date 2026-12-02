/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
*
* The Occupant Manager receives occupant data over HTTP from the License Id Reader app, see API.md, and writes it
* directly to the VISSR state storage, as a feeder does. It does not use the VISS interface.
* Occupant number X (1..5) is stored in the tree OccupantX, and the number of occupants in Vehicle.Occupant.Count.
**/

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/akamensky/argparse"
	"github.com/covesa/vissr/utils"
)

const maxOccupants = 5

// countPath is the data point that tells how many occupants (trees) that are populated.
const countPath = "Vehicle.Occupant.Count"

type OccupantData struct {
	API     string
	Vehicle string
}

// The root node Occupant is replaced by OccupantX where X = [1..5], see treePath().
var occupantData = []OccupantData{
	{"licenseId", "Occupant.Identification.LicenseId"},
	{"name", "Occupant.Identification.Name"},
	{"seat.Row", "Occupant.Position.SeatPosition.Row"},     // first element in seat array
	{"seat.Index", "Occupant.Position.SeatPosition.Index"}, // second element in seat array
	{"auth", "Occupant.Credentials.Token"},
}

// resetData lists the data points of an occupant that a reset erases (sets to the empty string).
// The occupant name is the minimum. The license id is erased as well, to reduce the risk of reading stale data.
var resetData = []string{
	"Occupant.Identification.Name",
	"Occupant.Identification.LicenseId",
}

// treePath returns path, which starts with the root node Occupant, in the tree of occupant number slot (1..5).
func treePath(slot int, path string) string {
	return "Occupant" + strconv.Itoa(slot) + strings.TrimPrefix(path, "Occupant")
}

// occupant holds what the manager needs to remember about a registered occupant. The data is also in the state storage.
type occupant struct {
	LicenseID string
	Name      string
	Row       string
	Index     string
	Auth      string
}

func (o *occupant) value(api string) string {
	switch api {
	case "licenseId":
		return o.LicenseID
	case "name":
		return o.Name
	case "seat.Row":
		return o.Row
	case "seat.Index":
		return o.Index
	case "auth":
		return o.Auth
	}
	return ""
}

func (o *occupant) setValue(api string, value string) {
	switch api {
	case "licenseId":
		o.LicenseID = value
	case "name":
		o.Name = value
	case "seat.Row":
		o.Row = value
	case "seat.Index":
		o.Index = value
	case "auth":
		o.Auth = value
	}
}

func (o *occupant) sameSeat(other *occupant) bool {
	return o.Row == other.Row && o.Index == other.Index
}

// Error codes of the interface, see API.md
const (
	errInvalidJSON      = "invalid_json"
	errMissingField     = "missing_field"
	errInvalidValue     = "invalid_value"
	errUnknownAction    = "unknown_action"
	errMethodNotAllowed = "method_not_allowed"
	errLimitReached     = "occupant_limit_reached"
	errSeatConflict     = "seat_conflict"
	errBodyTooLarge     = "body_too_large"
	errUnsupportedMedia = "unsupported_media_type"
	errStorage          = "storage_error"
	errNotFound         = "not_found"
)

type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string {
	return e.Code + ": " + e.Message
}

func newError(status int, code string, format string, args ...interface{}) *apiError {
	return &apiError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// manager holds the occupant slots. Slot i (0-based) is stored in the tree Occupant(i+1). Slots are filled in order
// and are only freed by a reset, so slots[0:count] are in use.
type manager struct {
	mu    sync.Mutex
	store storage
	slots [maxOccupants]*occupant
	count int
	now   func() string // time stamp of data points
}

func newManager(store storage) *manager {
	return &manager{store: store, now: utils.GetRfcTime}
}

func (m *manager) write(path string, value string, ts string) error {
	if err := m.store.Set(path, value, ts); err != nil {
		utils.Error.Printf("State storage write failed for %s: %s", path, err)
		return err
	}
	return nil
}

// restore rebuilds the slots from the state storage after a restart of the manager. The data is trusted
// only if Vehicle.Occupant.Count is in [1..5] and all data points of the occupants it covers can be read.
// Otherwise the manager starts with no occupants, and Count is set to 0.
func (m *manager) restore() {
	m.mu.Lock()
	defer m.mu.Unlock()
	countStr, found, err := m.store.Get(countPath)
	count, convErr := strconv.Atoi(countStr)
	if err != nil || !found || convErr != nil || count < 1 || count > maxOccupants {
		if err != nil {
			utils.Error.Printf("restore: could not read %s: %s", countPath, err)
		}
		if err == nil && (!found || (convErr == nil && count == 0)) {
			return // nothing registered
		}
		utils.Warning.Printf("restore: %s has the unusable value %q, setting it to 0", countPath, countStr)
		m.write(countPath, "0", m.now())
		return
	}
	var restored [maxOccupants]*occupant
	for i := 0; i < count; i++ {
		o := &occupant{}
		for _, d := range occupantData {
			value, found, err := m.store.Get(treePath(i+1, d.Vehicle))
			if err != nil || !found {
				utils.Warning.Printf("restore: could not read %s, starting without occupants", treePath(i+1, d.Vehicle))
				m.write(countPath, "0", m.now())
				return
			}
			o.setValue(d.API, value)
		}
		restored[i] = o
	}
	m.slots = restored
	m.count = count
	utils.Info.Printf("restore: %d occupants restored from the state storage", count)
}

// set stores the occupant, see API.md section 4.1. It returns the occupant number (1..5) that it was stored as.
func (m *manager) set(o *occupant) (int, *apiError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i := 0; i < m.count; i++ { // same license id: update
		if m.slots[i].LicenseID == o.LicenseID {
			idx = i
			for j := 0; j < m.count; j++ { // the seat must not be taken by another occupant
				if j != i && m.slots[j].sameSeat(o) {
					return 0, newError(409, errSeatConflict, "Seat %s,%s is registered for another occupant", o.Row, o.Index)
				}
			}
			break
		}
	}
	if idx == -1 {
		for i := 0; i < m.count; i++ { // same seat: the latest scan wins
			if m.slots[i].sameSeat(o) {
				idx = i
				break
			}
		}
	}
	isNew := false
	if idx == -1 {
		if m.count == maxOccupants {
			return 0, newError(409, errLimitReached, "Five occupants are already registered")
		}
		idx = m.count
		isNew = true
	}
	ts := m.now()
	for _, d := range occupantData {
		if err := m.write(treePath(idx+1, d.Vehicle), o.value(d.API), ts); err != nil {
			return 0, newError(500, errStorage, "Could not write to the state storage")
		}
	}
	if isNew {
		if err := m.write(countPath, strconv.Itoa(m.count+1), ts); err != nil {
			return 0, newError(500, errStorage, "Could not write to the state storage")
		}
		m.count++
	}
	stored := *o
	m.slots[idx] = &stored
	utils.Info.Printf("Occupant %d stored (new=%t), total %d", idx+1, isNew, m.count)
	return idx + 1, nil
}

// reset removes all occupants. The data points in resetData are erased for all five trees, whether in use or not.
func (m *manager) reset() *apiError {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := m.now()
	for slot := 1; slot <= maxOccupants; slot++ {
		for _, path := range resetData {
			if err := m.write(treePath(slot, path), "", ts); err != nil {
				return newError(500, errStorage, "Could not write to the state storage")
			}
		}
	}
	if err := m.write(countPath, "0", ts); err != nil {
		return newError(500, errStorage, "Could not write to the state storage")
	}
	m.slots = [maxOccupants]*occupant{}
	m.count = 0
	utils.Info.Printf("Occupants reset")
	return nil
}

func main() {
	parser := argparse.NewParser("occupantMgr", "Occupant manager: HTTP server that writes occupant data to the VISSR state storage")
	addr := parser.String("a", "address", &argparse.Options{Required: false, Help: "HTTP listen address", Default: ":8090"})
	stateDB := parser.Selector("d", "statestorage", []string{"redis", "memcache"}, &argparse.Options{Required: false,
		Help: "Statestorage must be either redis or memcache", Default: "memcache"})
	logFile := parser.Flag("", "logfile", &argparse.Options{Required: false, Help: "outputs to logfile in ./logs folder"})
	logLevel := parser.Selector("", "loglevel", []string{"trace", "debug", "info", "warn", "error", "fatal", "panic"}, &argparse.Options{
		Required: false, Help: "changes log output level", Default: "info"})
	if err := parser.Parse(os.Args); err != nil {
		fmt.Print(parser.Usage(err))
		os.Exit(1)
	}
	utils.InitLog("occupantMgr-log.txt", "./logs", *logFile, *logLevel)

	var store storage
	var err error
	switch *stateDB {
	case "memcache":
		store, err = newMemcacheStorage(memcacheSockFile, 30*time.Second)
	case "redis":
		store, err = newRedisStorage(redisSockFile, 30*time.Second)
	}
	if err != nil {
		utils.Error.Printf("Could not connect to the %s state storage: %s", *stateDB, err)
		os.Exit(1)
	}
	utils.Info.Printf("%s state storage initialised.", *stateDB)

	mgr := newManager(store)
	mgr.restore()
	server := newHTTPServer(*addr, mgr)
	utils.Info.Printf("Occupant manager listening on %s", *addr)
	utils.Error.Printf("HTTP server stopped: %s", server.ListenAndServe())
	os.Exit(1)
}
