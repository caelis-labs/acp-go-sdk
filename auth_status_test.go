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

func TestAuthStatusCapabilityAndSpeedCategory(t *testing.T) {
	for _, wire := range []string{`{}`, `{"status":null}`, `{"status":true}`, `{"status":{}}`} {
		var stable acp.AgentAuthCapabilities
		var draft v2.AgentAuthCapabilities
		if err := json.Unmarshal([]byte(wire), &stable); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(wire), &draft); err != nil {
			t.Fatal(err)
		}
		want := wire == `{"status":{}}`
		if (stable.Status != nil) != want || (draft.Status != nil) != want {
			t.Fatalf("auth.status support for %s: stable=%v draft=%v", wire, stable.Status != nil, draft.Status != nil)
		}
	}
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
