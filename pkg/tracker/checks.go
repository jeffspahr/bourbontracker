package tracker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
)

type EmptyCheck struct {
	At      time.Time `json:"at"`
	Listing string    `json:"listing"`
}

type BoardState struct {
	Empty map[string]EmptyCheck `json:"empty,omitempty"`
	Stop  *boardhttp.Cooldown   `json:"stop,omitempty"`
}

// A separate file keeps negative results and backoff out of public stock rows.
type CheckState map[string]BoardState

// LoadChecks shares restrictions across all outputs in a refresh directory.
// A one-off pilot with a different filename must observe the same cooldowns.
func LoadChecks(snapshot string) (CheckState, string, error) {
	path := filepath.Join(filepath.Dir(snapshot), "inventory-checks.state")
	if filepath.Clean(snapshot) == path {
		return nil, "", fmt.Errorf("%s is reserved for inventory checks", path)
	}
	state, err := ReadCheckState(path)
	return state, path, err
}

func ReadCheckState(path string) (CheckState, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return CheckState{}, nil
	}
	if err != nil {
		return nil, err
	}
	var state CheckState
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil || state == nil || !json.Valid(data) {
		return nil, fmt.Errorf("invalid check state in %s", path)
	}
	for name, entry := range state {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("missing source name in %s", path)
		}
		if stop := entry.Stop; stop != nil {
			if stop.Stage != "" && stop.Stage != boardhttp.StageRobots && stop.Stage != boardhttp.StageData {
				return nil, fmt.Errorf("invalid request stage for %s in %s", name, path)
			}
			denied := stop.Status == 401 || stop.Status == 403
			if stop.Host == "" || stop.Status < 100 || stop.Status > 599 || denied != stop.Until.IsZero() {
				return nil, fmt.Errorf("invalid access restriction for %s in %s", name, path)
			}
		}
		for code, check := range entry.Empty {
			if code == "" || check.At.IsZero() {
				return nil, fmt.Errorf("invalid empty check for %s in %s", name, path)
			}
		}
	}
	return state, nil
}

func (s CheckState) Write(path string) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return WriteSnapshot(path, data)
}

// RecordStop stores only access restrictions on failure. Never mark a lookup
// as successful until all of the requested inventory has been validated.
func (s CheckState) RecordStop(name string, err error) {
	var pause *boardhttp.Cooldown
	if errors.As(err, &pause) {
		old := s[name]
		old.Stop = pause
		s[name] = old
	}
}

// SaveStop persists access restrictions from single-source commands.
func (s CheckState) SaveStop(path, name string, err error) error {
	s.RecordStop(name, err)
	if s[name].Stop.Active() {
		return s.Write(path)
	}
	return nil
}
