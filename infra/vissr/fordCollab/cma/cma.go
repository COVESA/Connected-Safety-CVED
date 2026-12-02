/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
*
* The Crash Monitor Agent (CMA) subscribes to the airbag on the vehicle server. While it waits it reads the
* data it needs for the emergency messages, and when the airbag is released it sends two messages to the cloud
* server: a critical one and one with context data. The data point mapping is found in cvedmap.go.
**/

package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/akamensky/argparse"
	"github.com/covesa/vissr/utils"
	"github.com/gorilla/websocket"
)

var clientCert tls.Certificate
var caCertPool x509.CertPool

var CLOUD_URL = cloudUrl() // the vehicle server emulates a cloud server unless CMA_CLOUD_URL is set, e.g. to the docker/cloud server

func cloudUrl() string {
	if url := os.Getenv("CMA_CLOUD_URL"); url != "" {
		return url
	}
	return "http://0.0.0.0:8888"
}

// Websocket session init data, ADDR must only be defined once
var PORTNUM = "8080"
var ADDR = flag.String("addr", "localhost:"+PORTNUM, "http service address")

// pollInterval is how often the vehicle data is read, a time series gets one value per read
var pollInterval = 500 * time.Millisecond

const cloudAttempts = 3

// retryDelay is the time between attempts to send a message to the cloud server
var retryDelay = time.Second

func getNonce() string {
	return strconv.FormatUint(uint64(rand.Uint32()), 10)
}

func dialWebSocket() (*websocket.Conn, error) { // connects to the vehicle server
	scheme := "ws"
	if secConfig.TransportSec == "yes" {
		scheme = "wss"
		PORTNUM = secConfig.WsSecPort
		websocket.DefaultDialer.TLSClientConfig = &tls.Config{
			Certificates: []tls.Certificate{clientCert},
			RootCAs:      &caCertPool,
		}
	}
	dataSessionUrl := url.URL{Scheme: scheme, Host: *ADDR, Path: ""}
	dialer := websocket.Dialer{
		HandshakeTimeout: time.Second,
		ReadBufferSize:   1024,
		WriteBufferSize:  1024,
		Subprotocols:     []string{"VISSv2"},
	}
	conn, _, err := dialer.Dial(dataSessionUrl.String(), nil)
	return conn, err
}

func getWsResponse(conn *websocket.Conn, request []byte) (string, error) {
	if err := conn.WriteMessage(websocket.BinaryMessage, request); err != nil {
		return "", fmt.Errorf("request error: %w", err)
	}
	_, msg, err := conn.ReadMessage()
	if err != nil {
		return "", fmt.Errorf("response error: %w", err)
	}
	return string(msg), nil
}

// subscribeSession forwards the events of a subscription. The channel is closed when the connection is lost.
func subscribeSession(conn *websocket.Conn, eventChan chan map[string]interface{}) {
	defer close(eventChan)
	for {
		_, event, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var eventMap map[string]interface{}
		utils.MapRequest(string(event), &eventMap)
		eventChan <- eventMap
	}
}

// subscribeToAirbag subscribes to a release of the airbag. The returned channel delivers the events.
func subscribeToAirbag(conn *websocket.Conn) (chan map[string]interface{}, error) {
	request := `{"action":"subscribe","path":"Vehicle.Safety.Airbag.IsReleased","filter":{"variant":"change","parameter":{"logic-op":"gt", "diff":"0"}},"requestId":"233"}`
	response, err := getWsResponse(conn, []byte(request))
	if err != nil {
		return nil, err
	}
	var respMap map[string]interface{}
	utils.MapRequest(response, &respMap)
	if respMap == nil || respMap["error"] != nil {
		return nil, fmt.Errorf("subscription failed: %s", response)
	}
	eventChan := make(chan map[string]interface{}, 1)
	go subscribeSession(conn, eventChan)
	return eventChan, nil
}

// dataPoint is the value and time stamp of a get response, Found is false if the response has no data point.
type dataPoint struct {
	Value string
	Ts    string
	Found bool
}

// dpFromMap returns the data point of a get response, or of a subscription event: {"data": {"dp": {...}}}
func dpFromMap(respMap map[string]interface{}) dataPoint {
	dataMap, ok := respMap["data"].(map[string]interface{})
	if !ok {
		return dataPoint{}
	}
	dpMap, ok := dataMap["dp"].(map[string]interface{})
	if !ok {
		return dataPoint{}
	}
	value, ok := dpMap["value"].(string)
	if !ok || strings.HasPrefix(value, utils.InlineErrorPrefix) { // e.g. no data written yet to the state storage
		return dataPoint{}
	}
	ts, _ := dpMap["ts"].(string)
	return dataPoint{Value: value, Ts: ts, Found: true}
}

// vehicleReader reads a data point from the vehicle server. An error means that the connection to it is lost.
type vehicleReader func(path string) (dataPoint, error)

func wsReader(conn *websocket.Conn) vehicleReader {
	return func(path string) (dataPoint, error) {
		response, err := getWsResponse(conn, []byte(`{"action": "get", "path": "`+path+`", "requestId": "123"}`))
		if err != nil {
			return dataPoint{}, err
		}
		var respMap map[string]interface{}
		utils.MapRequest(response, &respMap)
		if respMap == nil || respMap["error"] != nil {
			return dataPoint{}, nil // e.g. no data yet while the vehicle feeder starts, it is read again in the next poll
		}
		return dpFromMap(respMap), nil
	}
}

// poll reads the data that the emergency messages need from the vehicle server into the snapshot. The number of
// occupants is read first, as it decides which occupant data points that are read.
func (s *snapshot) poll(read vehicleReader) error {
	count, err := read(occupantCountPath)
	if err != nil {
		return err
	}
	if count.Found {
		s.values[occupantCountPath] = count.Value
	}
	valuePaths, seriesPaths := readPaths(s.occupants())
	for _, path := range valuePaths {
		if path == occupantCountPath {
			continue
		}
		dp, err := read(path)
		if err != nil {
			return err
		}
		if dp.Found {
			s.values[path] = dp.Value
		}
	}
	for _, path := range seriesPaths {
		dp, err := read(path)
		if err != nil {
			return err
		}
		if dp.Found {
			s.series[path].add(dp.Value, dp.Ts)
		}
	}
	return nil
}

func postJSON(requestUrl string, body []byte) (int, []byte, error) {
	req, err := http.NewRequest("POST", requestUrl, bytes.NewBuffer(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Add("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	return resp.StatusCode, respBody, err
}

// sendToCloud sets the data points of a message on the cloud server, with a few retries.
func sendToCloud(items []dataItem) error {
	body, err := json.Marshal(map[string]interface{}{"data": items})
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 1; attempt <= cloudAttempts; attempt++ {
		utils.Info.Printf("HTTP Request: POST: %s %s\n", CLOUD_URL, body)
		status, respBody, err := postJSON(CLOUD_URL, body)
		switch {
		case err != nil:
			lastErr = err
		case status < 200 || status > 299 || bytes.Contains(respBody, []byte(`"error"`)):
			lastErr = fmt.Errorf("cloud server responded %d: %s", status, respBody)
		default:
			utils.Info.Printf("Response: %d, %s\n", status, respBody)
			return nil
		}
		utils.Error.Printf("Attempt %d of %d to send to the cloud server failed: %s", attempt, cloudAttempts, lastErr)
		if attempt < cloudAttempts {
			time.Sleep(retryDelay)
		}
	}
	return lastErr
}

// reportCrash sends the critical message and then the context message.
func (s *snapshot) reportCrash(messageId string, incidentTime string) error {
	critical := s.criticalMessage(messageId, incidentTime)
	context := s.contextMessage(messageId)
	utils.Info.Printf("The emergency data set is sent to the cloud server")
	err1 := sendToCloud(critical)
	err2 := sendToCloud(context) // sent also if the first message failed
	return errors.Join(err1, err2)
}

// run monitors the vehicle until the airbag is released and the crash is reported. It returns an error if the
// vehicle server cannot be used or the report to the cloud server failed.
func run(messageId string) error {
	eventConn, err := dialWebSocket()
	if err != nil {
		return fmt.Errorf("data session dial error: %w", err)
	}
	defer eventConn.Close()
	events, err := subscribeToAirbag(eventConn)
	if err != nil {
		return err
	}
	snap := newSnapshot()
	var pollConn *websocket.Conn
	defer func() {
		if pollConn != nil {
			pollConn.Close()
		}
	}()
	pollOnce := func() {
		if pollConn == nil {
			if pollConn, err = dialWebSocket(); err != nil {
				utils.Error.Printf("Data session dial error: %s", err)
				pollConn = nil
				return
			}
		}
		if err := snap.poll(wsReader(pollConn)); err != nil {
			utils.Error.Printf("Reading vehicle data failed: %s", err)
			pollConn.Close()
			pollConn = nil
		}
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case event, open := <-events:
			if !open {
				return errors.New("the airbag subscription was lost")
			}
			airbag := dpFromMap(event)
			if airbag.Found && airbag.Value == "true" {
				time.Sleep(100 * time.Millisecond) // the data written together with the airbag release shall be readable
				pollOnce()
				return snap.reportCrash(messageId, airbag.Ts) // the time stamp of the airbag event on the vehicle server
			}
		case <-ticker.C:
			pollOnce()
		}
	}
}

func main() {
	// Create new parser object
	parser := argparse.NewParser("print", "Crash Monitor Agent")

	// Create flags
	logFile := parser.Flag("", "logfile", &argparse.Options{Required: false, Help: "outputs to logfile in ./logs folder"})
	logLevel := parser.Selector("", "loglevel", []string{"trace", "debug", "info", "warn", "error", "fatal", "panic"}, &argparse.Options{
		Required: false,
		Help:     "changes log output level",
		Default:  "info"})

	// Parse input
	err := parser.Parse(os.Args)
	if err != nil {
		fmt.Print(parser.Usage(err))
		//exits due to required info not provided by user
		os.Exit(1)
	}

	utils.InitLog("cma-log.txt", "./logs", *logFile, *logLevel) //used in utils functions...

	readTransportSecConfig()
	utils.Info.Printf("secConfig.TransportSec=%s", secConfig.TransportSec)
	if secConfig.TransportSec == "yes" {
		caCertPool = *prepareTransportSecConfig()
	}

	time.Sleep(1 * time.Second) //give the server some time to startup...

	if err := run(getNonce()); err != nil {
		utils.Error.Printf("Crash Monitor Agent failed: %s", err)
		os.Exit(1)
	}
	utils.Info.Printf("Crash Monitor Agent successfully reported to cloud, so now it terminates")
	os.Exit(0)
}
