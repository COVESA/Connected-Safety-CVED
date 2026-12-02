/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
*
* The HTTP interface of the Occupant Manager, as specified in API.md.
**/

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/covesa/vissr/utils"
)

const (
	occupantURLPath = "/occupant"
	maxBodyBytes    = 4096
	maxLicenseIDLen = 64
	maxNameLen      = 128
	maxAuthLen      = 2048
	maxSeatNumber   = 255
)

func newHTTPServer(addr string, mgr *manager) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc(occupantURLPath, func(w http.ResponseWriter, r *http.Request) { handleOccupant(mgr, w, r) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, newError(http.StatusNotFound, errNotFound, "Unknown path, use %s", occupantURLPath))
	})
	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
}

func writeJSON(w http.ResponseWriter, status int, body map[string]string) {
	data, _ := json.Marshal(body)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(data)
}

func writeError(w http.ResponseWriter, e *apiError) {
	if e.Status == http.StatusMethodNotAllowed {
		w.Header().Set("Allow", "POST")
	}
	writeJSON(w, e.Status, map[string]string{"status": "error", "error": e.Code, "message": e.Message})
}

func handleOccupant(mgr *manager, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, newError(http.StatusMethodNotAllowed, errMethodNotAllowed, "Use POST"))
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, newError(http.StatusUnsupportedMediaType, errUnsupportedMedia, "Content-Type must be application/json"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, newError(http.StatusRequestEntityTooLarge, errBodyTooLarge, "The body is larger than %d bytes", maxBodyBytes))
		} else {
			writeError(w, newError(http.StatusBadRequest, errInvalidJSON, "Could not read the body"))
		}
		return
	}
	request, apiErr := parseRequest(body)
	if apiErr != nil {
		utils.Info.Printf("Request rejected: %s", apiErr.Error())
		writeError(w, apiErr)
		return
	}
	switch request.action {
	case "set":
		slot, apiErr := mgr.set(&request.occupant)
		if apiErr != nil {
			utils.Info.Printf("set failed: %s", apiErr.Error())
			writeError(w, apiErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "action": "set", "occupant": strconv.Itoa(slot)})
	case "reset":
		if apiErr := mgr.reset(); apiErr != nil {
			writeError(w, apiErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "action": "reset"})
	}
}

type request struct {
	action   string
	occupant occupant // only for set
}

// parseRequest validates the body and returns the request. All validation is done here, so that a rejected
// request changes nothing. Unknown fields are ignored.
func parseRequest(body []byte) (*request, *apiError) {
	var fields map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		return nil, newError(http.StatusBadRequest, errInvalidJSON, "The body is not a JSON object")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, newError(http.StatusBadRequest, errInvalidJSON, "The body has data after the JSON object")
	}
	actionValue, ok := fields["action"]
	if !ok {
		return nil, newError(http.StatusBadRequest, errMissingField, "action is required")
	}
	action, ok := actionValue.(string)
	if !ok {
		return nil, newError(http.StatusBadRequest, errInvalidValue, "action must be a string")
	}
	switch action {
	case "reset":
		return &request{action: action}, nil
	case "set":
		return parseSet(fields)
	}
	return nil, newError(http.StatusBadRequest, errUnknownAction, "Unknown action %q", truncate(action, 32))
}

func parseSet(fields map[string]interface{}) (*request, *apiError) {
	req := &request{action: "set"}
	var apiErr *apiError
	if req.occupant.LicenseID, apiErr = stringField(fields, "licenseId", true, 1, maxLicenseIDLen); apiErr != nil {
		return nil, apiErr
	}
	if req.occupant.Name, apiErr = stringField(fields, "name", false, 0, maxNameLen); apiErr != nil {
		return nil, apiErr
	}
	if req.occupant.Auth, apiErr = stringField(fields, "auth", false, 0, maxAuthLen); apiErr != nil {
		return nil, apiErr
	}
	seatValue, ok := fields["seat"]
	if !ok {
		return nil, newError(http.StatusBadRequest, errMissingField, "seat is required")
	}
	seat, ok := seatValue.([]interface{})
	if !ok {
		return nil, newError(http.StatusBadRequest, errInvalidValue, "seat must be an array")
	}
	if len(seat) != 2 {
		return nil, newError(http.StatusBadRequest, errInvalidValue, "seat must have exactly two elements")
	}
	names := [2]string{"seat[0]", "seat[1]"}
	var seatStr [2]string
	for i := range seat {
		s, ok := seat[i].(string)
		if !ok {
			return nil, newError(http.StatusBadRequest, errInvalidValue, "%s must be a string", names[i])
		}
		if !validSeatNumber(s) {
			return nil, newError(http.StatusBadRequest, errInvalidValue, "%s must be an integer in the range 1 to %d, as a string", names[i], maxSeatNumber)
		}
		seatStr[i] = s
	}
	req.occupant.Row, req.occupant.Index = seatStr[0], seatStr[1]
	return req, nil
}

// stringField returns the string value of the field. An absent optional field is the empty string.
func stringField(fields map[string]interface{}, name string, required bool, minLen int, maxLen int) (string, *apiError) {
	raw, ok := fields[name]
	if !ok {
		if required {
			return "", newError(http.StatusBadRequest, errMissingField, "%s is required", name)
		}
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", newError(http.StatusBadRequest, errInvalidValue, "%s must be a string", name)
	}
	if n := utf8.RuneCountInString(s); n < minLen || n > maxLen {
		return "", newError(http.StatusBadRequest, errInvalidValue, "%s must be %d to %d characters", name, minLen, maxLen)
	}
	return s, nil
}

// validSeatNumber accepts a decimal integer "1".."255" without sign, leading zeros or whitespace.
func validSeatNumber(s string) bool {
	if len(s) < 1 || len(s) > 3 || s[0] == '0' {
		return false
	}
	value := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		value = value*10 + int(s[i]-'0')
	}
	return value <= maxSeatNumber
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
