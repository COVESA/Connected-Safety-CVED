/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
*
* State storage access. A data point is stored under its path as the key, with the value {"value":"...","ts":"..."},
* which is what the VISSR feeder writes and the VISSR server reads.
**/

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/bradfitz/gomemcache/memcache"
	"github.com/go-redis/redis"
)

const (
	memcacheSockFile = "/var/tmp/vissv2/memcacheDB.sock"
	redisSockFile    = "/var/tmp/vissv2/redisDB.sock"
)

// storage is the part of the VISSR state storage that the manager uses.
type storage interface {
	// Set writes value, with time stamp ts, at path.
	Set(path string, value string, ts string) error
	// Get returns the value at path, found=false if there is none.
	Get(path string) (value string, found bool, err error)
}

// marshalDatapoint encodes the datapoint with encoding/json so that quotes, backslashes and control characters
// in a value cannot produce malformed JSON.
func marshalDatapoint(value string, ts string) ([]byte, error) {
	return json.Marshal(map[string]string{"value": value, "ts": ts})
}

func unmarshalDatapoint(data []byte) (string, error) {
	var dp map[string]string
	if err := json.Unmarshal(data, &dp); err != nil {
		return "", fmt.Errorf("corrupt data point: %w", err)
	}
	return dp["value"], nil
}

type memcacheStorage struct {
	client *memcache.Client
}

// newMemcacheStorage connects to the memcache daemon at address (a UDS file or host:port). The daemon is started by
// the VISSR server, so ping is retried for up to wait.
func newMemcacheStorage(address string, wait time.Duration) (*memcacheStorage, error) {
	client := memcache.New(address)
	deadline := time.Now().Add(wait)
	for {
		err := client.Ping()
		if err == nil {
			return &memcacheStorage{client: client}, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (s *memcacheStorage) Set(path string, value string, ts string) error {
	dp, err := marshalDatapoint(value, ts)
	if err != nil {
		return err
	}
	return s.client.Set(&memcache.Item{Key: path, Value: dp})
}

func (s *memcacheStorage) Get(path string) (string, bool, error) {
	item, err := s.client.Get(path)
	if errors.Is(err, memcache.ErrCacheMiss) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	value, err := unmarshalDatapoint(item.Value)
	return value, err == nil, err
}

type redisStorage struct {
	client *redis.Client
}

func newRedisStorage(sockFile string, wait time.Duration) (*redisStorage, error) {
	client := redis.NewClient(&redis.Options{Network: "unix", Addr: sockFile, Password: "", DB: 1})
	deadline := time.Now().Add(wait)
	for {
		err := client.Ping().Err()
		if err == nil {
			return &redisStorage{client: client}, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (s *redisStorage) Set(path string, value string, ts string) error {
	dp, err := marshalDatapoint(value, ts)
	if err != nil {
		return err
	}
	return s.client.Set(path, string(dp), time.Duration(0)).Err()
}

func (s *redisStorage) Get(path string) (string, bool, error) {
	data, err := s.client.Get(path).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	value, err := unmarshalDatapoint([]byte(data))
	return value, err == nil, err
}
