package acp_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	acp "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
)

func TestAuthStatusReceiverSemantics(t *testing.T) {
	for name, makePayload := range map[string]func() any{
		"v1 response":     func() any { return new(acp.AuthStatusResponse) },
		"v1 notification": func() any { return new(acp.AuthStatusUpdateNotification) },
		"v2 response":     func() any { return new(v2.AuthStatusResponse) },
		"v2 notification": func() any { return new(v2.AuthStatusUpdateNotification) },
	} {
		t.Run(name, func(t *testing.T) {
			for _, wire := range []string{`{}`, `{"state":null}`, `{"state":42}`} {
				if err := json.Unmarshal([]byte(wire), makePayload()); err == nil {
					t.Fatalf("accepted invalid state in %s", wire)
				}
			}
			checkAuthWireRoundTrip(t, makePayload(),
				`{"state":"_future","accounts":[null,{"active":true},{"label":"Primary","active":"invalid","email":null,"_meta":{"entry":true}},{"label":null},{"label":"Secondary","active":false}],"_meta":{"number":9007199254740993}}`,
				`{"state":"_future","accounts":[{"_meta":{"entry":true},"label":"Primary"},{"active":false,"label":"Secondary"}],"_meta":{"number":9007199254740993}}`,
			)
			checkAuthWireRoundTrip(t, makePayload(),
				`{"state":"unknown","accounts":{"label":"invalid list"},"_meta":"invalid metadata"}`,
				`{"state":"unknown"}`,
			)
		})
	}
}

func TestAgentAuthCapabilitiesEmbedded(t *testing.T) {
	var extended struct {
		acp.AgentAuthCapabilities
		Provider string `json:"provider"`
	}
	const wire = `{"provider":"example","status":{},"logout":{},"_meta":{"extension":true}}`
	if err := json.Unmarshal([]byte(wire), &extended); err != nil {
		t.Fatal(err)
	}
	if extended.Provider != "example" || extended.Status == nil || extended.Logout == nil || string(extended.Meta["extension"]) != "true" {
		t.Fatalf("decoded %+v, want provider and embedded capabilities from %s", extended, wire)
	}
}

func TestStableAgentAuthCapabilitiesDirectDecode(t *testing.T) {
	var auth acp.AgentAuthCapabilities
	checkAuthWireRoundTrip(t, &auth, `{"status":{},"logout":{},"_meta":{"extension":true}}`, `{"status":{},"logout":{},"_meta":{"extension":true}}`)
	for _, wire := range []string{`{}`, `null`} {
		if err := json.Unmarshal([]byte(wire), &auth); err != nil {
			t.Fatal(err)
		}
		if auth.Status == nil || auth.Logout == nil || string(auth.Meta["extension"]) != "true" {
			t.Fatalf("decoding %s cleared existing capabilities: %+v", wire, auth)
		}
	}
	checkAuthWireRoundTrip(t, &auth, `{"status":null}`, `{"logout":{},"_meta":{"extension":true}}`)
	if err := json.Unmarshal([]byte(`{"status":true}`), &auth); err == nil {
		t.Fatal("direct decoding accepted a malformed status capability")
	}
}

func TestAuthStatusCapabilityAdvertisement(t *testing.T) {
	for _, wire := range []string{`{}`, `{"status":null}`, `{"status":true}`, `{"status":{}}`} {
		var stable acp.AgentCapabilities
		var draft v2.AgentAuthCapabilities
		if err := json.Unmarshal([]byte(`{"auth":`+wire+`}`), &stable); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(wire), &draft); err != nil {
			t.Fatal(err)
		}
		want := wire == `{"status":{}}`
		if (stable.Auth.Status != nil) != want || (draft.Status != nil) != want {
			t.Fatalf("auth.status support for %s: stable=%v draft=%v", wire, stable.Auth.Status != nil, draft.Status != nil)
		}
	}

	var stable acp.AgentCapabilities
	const wire = `{"auth":{"status":true,"logout":{},"_meta":{"number":9007199254740993}},"loadSession":true}`
	if err := json.Unmarshal([]byte(wire), &stable); err != nil {
		t.Fatal(err)
	}
	if stable.Auth.Status != nil || stable.Auth.Logout == nil || string(stable.Auth.Meta["number"]) != "9007199254740993" || !stable.LoadSession {
		t.Fatalf("decoding malformed status lost sibling capabilities: %+v", stable)
	}
	for _, wire := range []string{`{"auth":true}`, `{"auth":{"logout":true}}`, `{"auth":{"_meta":true}}`} {
		if err := json.Unmarshal([]byte(wire), &stable); err == nil {
			t.Fatalf("accepted malformed capability in %s", wire)
		}
	}
}

func TestSessionConfigOptionSpeedCategory(t *testing.T) {
	for _, category := range []any{acp.SessionConfigOptionCategorySpeed, v2.SessionConfigOptionCategorySpeed} {
		got, err := json.Marshal(category)
		if err != nil || string(got) != `"speed"` {
			t.Fatalf("%T encoded as %s (%v)", category, got, err)
		}
	}
}

func checkAuthWireRoundTrip(t *testing.T, value any, wire, want string) {
	t.Helper()
	if err := json.Unmarshal([]byte(wire), value); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var actual, expected any
	actualDecoder := json.NewDecoder(bytes.NewReader(encoded))
	actualDecoder.UseNumber()
	if err := actualDecoder.Decode(&actual); err != nil {
		t.Fatal(err)
	}
	expectedDecoder := json.NewDecoder(strings.NewReader(want))
	expectedDecoder.UseNumber()
	if err := expectedDecoder.Decode(&expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("got %s, want %s", encoded, want)
	}
}
