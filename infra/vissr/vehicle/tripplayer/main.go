package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bradfitz/gomemcache/memcache"
)

const (
	defaultMemcacheSock = "/var/tmp/vissv2/memcacheDB.sock"
	airbagPath          = "Vehicle.Safety.Airbag.IsReleased"
	occupantCountPath   = "Vehicle.Occupant.Count"
)

type tripDataPoint struct {
	Ts    string `json:"ts"`
	Value string `json:"value"`
}

type tripSignal struct {
	Path string          `json:"path"`
	DP   []tripDataPoint `json:"dp"`
}

func nowRFC3339() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

func connectMemcache(addr string, wait time.Duration) (*memcache.Client, error) {
	client := memcache.New(addr)
	deadline := time.Now().Add(wait)
	for {
		if err := client.Ping(); err == nil {
			return client, nil
		} else if time.Now().After(deadline) {
			return nil, fmt.Errorf("memcache at %s not reachable: %w", addr, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func writeDatapoint(client *memcache.Client, path string, value string, ts string) error {
	payload, err := json.Marshal(map[string]string{"value": value, "ts": ts})
	if err != nil {
		return err
	}
	return client.Set(&memcache.Item{Key: path, Value: payload})
}

func isProtectedOccupantPath(path string) bool {
	if path == occupantCountPath {
		return true
	}
	if !strings.HasPrefix(path, "Occupant") {
		return false
	}
	return strings.Contains(path, ".Identification.") ||
		strings.Contains(path, ".Position.SeatPosition.") ||
		strings.Contains(path, ".Credentials.")
}

func initState(client *memcache.Client) error {
	ts := nowRFC3339()
	if err := writeDatapoint(client, airbagPath, "false", ts); err != nil {
		return err
	}
	if _, err := client.Get(occupantCountPath); errors.Is(err, memcache.ErrCacheMiss) {
		if err := writeDatapoint(client, occupantCountPath, "0", ts); err != nil {
			return err
		}
	}
	return nil
}

func playTrip(client *memcache.Client, tripFile string, stepDelay time.Duration) error {
	raw, err := os.ReadFile(tripFile)
	if err != nil {
		return err
	}
	var signals []tripSignal
	if err := json.Unmarshal(raw, &signals); err != nil {
		return fmt.Errorf("invalid trip JSON %s: %w", tripFile, err)
	}

	steps := 0
	for _, s := range signals {
		if len(s.DP) > steps {
			steps = len(s.DP)
		}
	}
	if steps == 0 {
		return fmt.Errorf("trip %s has no data points", tripFile)
	}

	// Play non-airbag signals first in each step, then the airbag signal last so that
	// all crash-step telemetry is in Memcache before the airbag subscription fires.
	for step := 0; step < steps; step++ {
		ts := nowRFC3339()
		var airbagVal string
		hasAirbag := false

		for _, s := range signals {
			if step >= len(s.DP) || isProtectedOccupantPath(s.Path) {
				continue
			}
			if s.Path == airbagPath {
				airbagVal = s.DP[step].Value
				hasAirbag = true
				continue
			}
			if err := writeDatapoint(client, s.Path, s.DP[step].Value, ts); err != nil {
				return fmt.Errorf("write %s: %w", s.Path, err)
			}
		}
		if hasAirbag {
			if err := writeDatapoint(client, airbagPath, airbagVal, ts); err != nil {
				return fmt.Errorf("write %s: %w", airbagPath, err)
			}
		}

		if step < steps-1 {
			time.Sleep(stepDelay)
		}
	}
	return nil
}

func main() {
	addr := flag.String("addr", defaultMemcacheSock, "memcache socket or host:port")
	wait := flag.Duration("wait", 30*time.Second, "max time to wait for memcache")
	doInit := flag.Bool("init", false, "initialize baseline vehicle state without overwriting occupants")
	resetAirbag := flag.Bool("reset-airbag", false, "reset Vehicle.Safety.Airbag.IsReleased to false")
	tripFile := flag.String("trip", "", "path to trip JSON file to replay")
	stepDelay := flag.Duration("step", time.Second, "delay between trip steps")
	flag.Parse()

	client, err := connectMemcache(*addr, *wait)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tripplayer: %v\n", err)
		os.Exit(1)
	}

	switch {
	case *doInit:
		if err := initState(client); err != nil {
			fmt.Fprintf(os.Stderr, "tripplayer: init failed: %v\n", err)
			os.Exit(1)
		}
	case *resetAirbag:
		if err := writeDatapoint(client, airbagPath, "false", nowRFC3339()); err != nil {
			fmt.Fprintf(os.Stderr, "tripplayer: reset airbag failed: %v\n", err)
			os.Exit(1)
		}
	case *tripFile != "":
		if err := playTrip(client, *tripFile, *stepDelay); err != nil {
			fmt.Fprintf(os.Stderr, "tripplayer: play trip failed: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "tripplayer: specify -init, -reset-airbag, or -trip <file>")
		os.Exit(1)
	}
}
