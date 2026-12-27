package tracker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
)

func TestPreserveDenyUntilAccessIsConfirmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory.state")
	state, err := ReadCheckState(path)
	if err != nil {
		t.Fatal(err)
	}
	state.RecordStop("Board", fmt.Errorf("lookup: %w", &boardhttp.Cooldown{Host: "example.test", Status: 403, Stage: boardhttp.StageRobots}))
	state.RecordStop("Board", errors.New("transient failure"))
	state.RecordStop("Other", &boardhttp.Cooldown{Host: "second.test", Status: 429, Until: time.Now().Add(-time.Second)})
	if err := state.Write(path); err != nil {
		t.Fatal(err)
	}
	reloaded, err := ReadCheckState(path)
	if err != nil || !reloaded["Board"].Stop.Active() || reloaded["Other"].Stop.Active() || reloaded["Board"].Stop.Status != 403 {
		t.Fatal(reloaded, err)
	}
	if reloaded["Board"].Stop.Stage != boardhttp.StageRobots {
		t.Fatal("lost robots check after restart")
	}
}

func TestRejectCorruptCheckState(t *testing.T) {
	for _, data := range []string{
		"null", "{} {}", `{"Wake":{"stpo":{}}}`, `{"Wake":{"stop":{}}}`,
		`{"Wake":{"stop":{"host":"wakeabc.com","status":429}}}`,
		`{"Wake":{"stop":{"host":"wakeabc.com","status":403,"stage":"unknown"}}}`,
		`{"Wake":{"stop":{"host":"wakeabc.com","status":403,"until":"2026-01-01T00:00:00Z"}}}`,
		`{"Wake":{"empty":{"12345":{}}}}`,
	} {
		file := filepath.Join(t.TempDir(), "checks")
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadCheckState(file); err == nil {
			t.Fatal("accepted malformed check state", data)
		}
	}
}

func TestStateSharedByOutputDirectory(t *testing.T) {
	dir := t.TempDir()
	state, path, err := LoadChecks(filepath.Join(dir, "regional.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.SaveStop(path, "warehouse", &boardhttp.Cooldown{Host: "example.test", Status: 403}); err != nil {
		t.Fatal(err)
	}
	next, same, err := LoadChecks(filepath.Join(dir, "pilot.json"))
	if err != nil || same != path || !next["warehouse"].Stop.Active() {
		t.Fatal(next, same, err)
	}
	if _, _, err := LoadChecks(path); err == nil {
		t.Fatal("accepted inventory output that would erase access restrictions")
	}
}
