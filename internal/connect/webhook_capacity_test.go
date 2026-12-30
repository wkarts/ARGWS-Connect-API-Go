package connect

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestWebhookCapacityAndPersistence(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	targets := make([]Target, maxWebhooksPerInstance-1)
	for n := range targets {
		targets[n] = Target{Name: fmt.Sprintf("destination-%d", n+2), URL: fmt.Sprintf("https://fixture.invalid/%d", n+2), Headers: map[string]string{"X-Synthetic": fmt.Sprint(n)}, Events: []string{"MESSAGES_UPSERT"}, PhoneNumbers: []string{"5511999990000"}}
	}
	write := func(additional []Target, code int) {
		raw, err := json.Marshal(map[string]any{"webhook": WebhookInput{Additional: &additional}})
		if err != nil {
			t.Fatal(err)
		}
		want(t, s, "POST", "/webhook/set/one", "one-token", string(raw), code)
	}
	read := func() Webhook {
		var result Webhook
		raw := want(t, s, "GET", "/webhook/find/one", "one-token", "", 200)
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	write(targets, 201)
	result := read()
	if len(result.Additional) != 511 || result.Additional[442].Name != "destination-444" || result.Additional[442].Headers["X-Synthetic"] != "442" || result.Additional[442].PhoneNumbers[0] != "5511999990000" {
		t.Fatal("large configuration did not roundtrip independently")
	}
	write(append(targets, Target{Name: "excess"}), 400)
	if len(read().Additional) != 511 {
		t.Fatal("rejected change altered stored configuration")
	}
	// Omitted list remains compatible with existing clients.
	want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":false,"url":""}}`, 201)
	if len(read().Additional) != 511 {
		t.Fatal("legacy update erased targets")
	}
	targets = append(targets[:1], targets[2:]...)
	write(targets, 201)
	if result := read(); len(result.Additional) != 510 || result.Additional[1].Name != "destination-4" || result.Additional[1].Headers["X-Synthetic"] != "2" {
		t.Fatal("removal shifted destination configuration incorrectly")
	}
	write([]Target{}, 201)
	if len(read().Additional) != 0 {
		t.Fatal("explicit removal did not persist")
	}
}
