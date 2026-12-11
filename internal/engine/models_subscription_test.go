package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCodexModelCatalogReadsPagesUsingRuntimeModelIDs(t *testing.T) {
	replies := strings.Join([]string{
		`{"id":1,"result":{}}`,
		`{"method":"notice","params":{}}`,
		`{"id":2,"result":{"data":[{"id":"catalog-id","model":"runtime-model","displayName":"Runtime Model"}],"nextCursor":"page-2"}}`,
		`{"id":3,"result":{"data":[{"model":"second","displayName":"Second"}],"nextCursor":null}}`,
	}, "\n")
	var requests bytes.Buffer
	got, err := codexModelCatalog(json.NewEncoder(&requests), bufio.NewScanner(strings.NewReader(replies)))
	want := []ModelOption{{ID: "runtime-model", Name: "Runtime Model"}, {ID: "second", Name: "Second"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %#v, %v; want %#v", got, err, want)
	}
	wantMethods := []string{"initialize", "initialized", "model/list", "model/list"}
	decoder := json.NewDecoder(&requests)
	for i, want := range wantMethods {
		var request struct {
			Method string `json:"method"`
			Params struct {
				Cursor string `json:"cursor"`
			} `json:"params"`
		}
		if err := decoder.Decode(&request); err != nil || request.Method != want {
			t.Fatalf("request %d = %#v, %v; want %s", i+1, request, err, want)
		}
		if i == 3 && request.Params.Cursor != "page-2" {
			t.Fatalf("second page request missed cursor: %#v", request)
		}
	}
	if decoder.More() {
		t.Fatal("model discovery sent an extra client request")
	}
}

func TestClaudeModelCatalogUsesOnlyInitializeControl(t *testing.T) {
	replies := strings.Join([]string{
		`{"type":"system","subtype":"status"}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"different","response":{"models":[{"value":"wrong"}]}}}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"weaver-models","response":{"models":[{"value":"sonnet","displayName":"Sonnet"}]}}}`,
	}, "\n")
	var requests bytes.Buffer
	got, err := claudeModelCatalog(json.NewEncoder(&requests), bufio.NewScanner(strings.NewReader(replies)))
	if err != nil || !reflect.DeepEqual(got, []ModelOption{{ID: "sonnet", Name: "Sonnet"}}) {
		t.Fatalf("catalog = %#v, %v", got, err)
	}
	var request struct {
		Type    string `json:"type"`
		Request struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	decoder := json.NewDecoder(&requests)
	if err := decoder.Decode(&request); err != nil || request.Type != "control_request" || request.Request.Subtype != "initialize" || decoder.More() {
		t.Fatalf("expected only control initialize, got %#v (%v)", request, err)
	}
}

func TestAgyModelCatalogReadsOnlyStructuredModelData(t *testing.T) {
	output := `{"status":"SUCCESS","response":"gemini-3.8-flash-high\tGemini 3.8 Flash (High)","command":{"name":"models","data":{"models":[{"id":"gemini-3.8-flash-high","label":"Gemini 3.8 Flash (High)"},{"id":"gemini-3.1-pro-low","label":"Gemini 3.1 Pro (Low)"}]}}}`
	want := []ModelOption{{ID: "gemini-3.8-flash-high", Name: "Gemini 3.8 Flash (High)"}, {ID: "gemini-3.1-pro-low", Name: "Gemini 3.1 Pro (Low)"}}
	if got, err := parseAgyModelCatalog([]byte(output)); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %#v, %v; want %#v", got, err, want)
	}
	if _, err := parseAgyModelCatalog([]byte(`{"status":"SUCCESS","response":"unexpected text"}`)); err == nil {
		t.Fatal("the absence of a model list was treated as an empty catalog")
	}
}
