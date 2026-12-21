package alerts

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

func TestDeliveryFailureLogsOnlyBatchTotals(t *testing.T) {
	t.Setenv("MAILGUN_DOMAIN", "example.org")
	t.Setenv("MAILGUN_API_KEY", "unused")
	m, err := NewMailer("", "")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the real client against a local fake. Neither a provider
	// response nor an individual subscriber should appear in public CI.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.FormValue("to") == "first@example.org" {
			w.Write([]byte(`{"id":"private-message-id","message":"Queued"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"message":"private-provider-detail"}`))
	}))
	defer server.Close()
	m.mg.SetAPIBase(server.URL + "/v3")
	var output bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&output)
	subs := []Subscriber{
		{Enabled: true, ID: "private-first", Email: "first@example.org"},
		{Enabled: true, ID: "private-second", Email: "second@example.org"},
	}
	items := map[string][]AlertItem{"private-first": {{}}, "private-second": {{}}}
	err = m.SendAlertBatch(subs, items)
	if err == nil || !strings.Contains(output.String(), "sent=1 failed=1") {
		t.Fatalf("expected a partial failure and batch totals, got %v, %s", err, output.String())
	}
	if strings.Contains(output.String()+err.Error(), "private-") || strings.Contains(output.String(), "@example.org") {
		t.Error("delivery exposed individual subscriber or provider data")
	}
}

func TestRegionalIdentity(t *testing.T) {
	va := tracker.InventoryItem{State: "VA", StoreID: "1", ProductID: "42", Quantity: 4}
	nc := va
	nc.State = "NC"
	changes := DetectChanges([]tracker.InventoryItem{va}, []tracker.InventoryItem{va, nc})
	if len(changes.NewItems) != 1 || changes.NewItems[0].State != "NC" {
		t.Fatalf("lost NC item: %+v", changes)
	}
}

func TestAlertPreferences(t *testing.T) {
	newItem := tracker.InventoryItem{State: "NC", County: "Wake", StoreID: "1", ProductID: "42", ProductName: "BLANTONS SINGLE BARREL", Quantity: 4}
	up, down := newItem, newItem
	up.StoreID = "2"
	down.StoreID = "3"
	beforeUp, beforeDown := up, down
	beforeUp.Quantity = 1
	beforeDown.Quantity = 5
	changes := DetectChanges([]tracker.InventoryItem{beforeUp, beforeDown}, []tracker.InventoryItem{newItem, up, down})
	prefs := Preferences{Counties: []string{"Wake"}, Products: []string{"Blanton's"}, ProductIDs: []string{"wake-42"}}
	for _, tc := range []struct {
		on   *AlertOn
		want int
	}{
		{nil, 1}, {&AlertOn{}, 0}, {&AlertOn{NewProductAtStore: true}, 1}, {&AlertOn{QuantityIncrease: true}, 1},
		{&AlertOn{NewProductAtStore: true, QuantityIncrease: true}, 2},
	} {
		prefs.AlertOn = tc.on
		items := changes.ForSubscriber(prefs)
		if len(items) != tc.want {
			t.Fatalf("events %+v: expected %d, got %v", tc.on, tc.want, items)
		}
		if tc.on != nil && tc.on.QuantityIncrease && items[len(items)-1].PreviousQuantity != 1 {
			t.Fatal("missing previous quantity")
		}
	}
	prefs.MinQuantity = 5
	if len(changes.ForSubscriber(prefs)) != 0 {
		t.Fatal("minimum quantity ignored")
	}
	va := tracker.InventoryItem{State: "VA", ProductID: "42"}
	if matchesPreferences(va, Preferences{Counties: []string{"Wake"}}) || matchesPreferences(va, Preferences{ProductIDs: []string{"wake-42"}}) {
		t.Fatal("Wake-only preference matched VA")
	}
	if !matchesPreferences(va, Preferences{States: []string{"VA", "NC"}, Counties: []string{"Wake"}}) {
		t.Fatal("county preference excluded an explicitly requested state")
	}
}

func TestDeliveryConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subscriptions.json")
	for _, tc := range []struct {
		fields  string
		enabled bool
	}{
		{`"subscribers":[]`, true},
		{`"mailgun":{"from_name":"Test"}`, true},
		{`"smtp":{"enabled":false}`, false},
		{`"smtp":{"enabled":true}`, true},
		{`"smtp":{"enabled":true},"mailgun":{"enabled":false}`, false},
		{`"mailgun":{"enabled":true}`, true},
	} {
		if err := os.WriteFile(path, []byte(`{"version":"1",`+tc.fields+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if err != nil || cfg.Mailgun.Enabled != tc.enabled {
			t.Fatalf("config %s: %+v, %v", tc.fields, cfg, err)
		}
	}
}

func TestTextAndHTMLAlerts(t *testing.T) {
	t.Setenv("MAILGUN_DOMAIN", "example.com")
	t.Setenv("MAILGUN_API_KEY", "unused")
	m, err := NewMailer("", "")
	if err != nil {
		t.Fatal(err)
	}
	data := EmailData{TotalChanges: 1, Items: []AlertItem{{InventoryItem: tracker.InventoryItem{ProductName: "Booker's & Company", Quantity: 4}, PreviousQuantity: 2}}}
	var plain, html bytes.Buffer
	if err := m.textTmpl.Execute(&plain, data); err != nil {
		t.Fatal(err)
	}
	if err := m.htmlTmpl.Execute(&html, data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain.String(), "Booker's & Company") || !strings.Contains(html.String(), "&amp; Company") ||
		!strings.Contains(plain.String(), "up from 2") || !strings.Contains(html.String(), "up from 2") {
		t.Fatal("incorrect email escaping or missing change details")
	}
}
