package agenthub

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/monstercameron/GoWebComponents/v8/exp/agentbridge"
	"github.com/monstercameron/GoWebComponents/v8/events"
	"github.com/monstercameron/GoWebComponents/v8/state"
)

// describeResult mirrors the bridge.describe ack payload for assertions.
type describeResult struct {
	Commands []string `json:"commands"`
	Atoms    []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"atoms"`
	Events []struct {
		Topic       string `json:"topic"`
		Subscribers int    `json:"subscribers"`
	} `json:"events"`
}

// TestEndToEndDescribeAndWaitForOverWebSocket proves the two control verbs that
// make the bridge agentically self-describing actually work across a real
// socket: bridge.describe returns the atom + event vocabulary (so an agent
// learns what it can drive without reading source), and bridge.wait-for
// resolves an atom predicate that is already satisfied. Both are reached
// through the hub's HTTP command API, the same path the MCP layer uses.
func TestEndToEndDescribeAndWaitForOverWebSocket(t *testing.T) {
	parseHub, parseErr := NewAgentHub()
	if parseErr != nil {
		t.Fatalf("new hub: %v", parseErr)
	}
	parseServer := httptest.NewServer(parseHub)
	defer parseServer.Close()

	agentbridge.RegisterReadCommands()
	agentbridge.RegisterWriteCommands()
	agentbridge.RegisterControlCommands()
	agentbridge.SetAgentModeActive(true)
	defer agentbridge.SetAgentModeActive(false)

	// Seed a known atom and a known event topic so describe has vocabulary to
	// report and an agent could discover both.
	if parseSeedErr := state.ApplySnapshot(state.Snapshot{"control.mode": "edit"}); parseSeedErr != nil {
		t.Fatalf("seed atom: %v", parseSeedErr)
	}
	parseUnsub := events.Subscribe[string]("control.saved", func(string) {})
	defer parseUnsub()

	parseWSURL := "ws" + strings.TrimPrefix(parseServer.URL, "http") + "/gwc-agent?token=" + parseHub.Token()
	parseConn, _, parseDialErr := websocket.DefaultDialer.Dial(parseWSURL, nil)
	if parseDialErr != nil {
		t.Fatalf("dial hub: %v", parseDialErr)
	}
	parseClient := agentbridge.NewBridgeClient("control-app", "build-1")
	go parseClient.RunLoop(&gorillaSocket{conn: parseConn})
	parseSessionID := waitForActiveSession(t, parseHub)

	// --- describe: the agent's "what can I control here?" call. ---
	parseAck := postCommand(t, parseServer.URL, parseHub.Token(), apiCommandRequest{
		Session: parseSessionID,
		Name:    "bridge.describe",
	})
	if parseAck.OK == nil || !*parseAck.OK {
		t.Fatalf("describe ack not ok: %+v", parseAck.Error)
	}
	var parseDesc describeResult
	if parseErr := json.Unmarshal(parseAck.Payload, &parseDesc); parseErr != nil {
		t.Fatalf("decode describe: %v", parseErr)
	}
	if !describeHasAtom(parseDesc, "control.mode") {
		t.Fatalf("describe omitted the seeded atom; atoms=%+v", parseDesc.Atoms)
	}
	if !describeHasCommand(parseDesc, "bridge.set-atom") {
		t.Fatalf("describe omitted the registered commands; got %v", parseDesc.Commands)
	}
	// The event topic with its subscriber count is what makes publish
	// discoverable rather than a silent guess.
	if !describeHasEvent(parseDesc, "control.saved", 1) {
		t.Fatalf("describe omitted the seeded event topic (or wrong count); events=%+v", parseDesc.Events)
	}

	// --- wait-for: an already-satisfied atom predicate resolves promptly. ---
	parseWaitAck := postCommand(t, parseServer.URL, parseHub.Token(), apiCommandRequest{
		Session: parseSessionID,
		Name:    "bridge.wait-for",
		Payload: json.RawMessage(`{"timeoutMs":1000,"atom":{"id":"control.mode","equals":"edit"}}`),
	})
	if parseWaitAck.OK == nil || !*parseWaitAck.OK {
		t.Fatalf("wait-for ack not ok: %+v", parseWaitAck.Error)
	}

	// --- wait-for: an unsatisfiable predicate times out with a structured code. ---
	parseTimeoutAck := postCommand(t, parseServer.URL, parseHub.Token(), apiCommandRequest{
		Session: parseSessionID,
		Name:    "bridge.wait-for",
		Payload: json.RawMessage(`{"timeoutMs":80,"atom":{"id":"control.mode","equals":"never"}}`),
	})
	if parseTimeoutAck.OK == nil || *parseTimeoutAck.OK {
		t.Fatalf("expected wait-for to time out")
	}
	if parseTimeoutAck.Error == nil || parseTimeoutAck.Error.Code != agentbridge.ErrorCodeTimeout {
		t.Fatalf("expected timeout code, got %+v", parseTimeoutAck.Error)
	}
}

// TestEndToEndUndoAndDescribeFieldsOverWebSocket proves the trustworthy-autonomy
// additions over a real socket: describe surfaces mountable components and
// publishable (typed-codec) topics, and a set-atom is fully reversible via
// bridge.undo — the agent can change live state and cleanly roll it back.
func TestEndToEndUndoAndDescribeFieldsOverWebSocket(t *testing.T) {
	parseHub, parseErr := NewAgentHub()
	if parseErr != nil {
		t.Fatalf("new hub: %v", parseErr)
	}
	parseServer := httptest.NewServer(parseHub)
	defer parseServer.Close()

	agentbridge.RegisterReadCommands()
	agentbridge.RegisterWriteCommands()
	agentbridge.RegisterControlCommands()
	agentbridge.SetAgentModeActive(true)
	defer agentbridge.SetAgentModeActive(false)

	// Vocabulary describe should surface: a typed-publishable topic.
	events.RegisterTopic[string]("undo.saved")
	if parseSeedErr := state.ApplySnapshot(state.Snapshot{"undo.mode": "view"}); parseSeedErr != nil {
		t.Fatalf("seed atom: %v", parseSeedErr)
	}

	parseWSURL := "ws" + strings.TrimPrefix(parseServer.URL, "http") + "/gwc-agent?token=" + parseHub.Token()
	parseConn, _, parseDialErr := websocket.DefaultDialer.Dial(parseWSURL, nil)
	if parseDialErr != nil {
		t.Fatalf("dial hub: %v", parseDialErr)
	}
	parseClient := agentbridge.NewBridgeClient("undo-app", "build-1")
	go parseClient.RunLoop(&gorillaSocket{conn: parseConn})
	parseSessionID := waitForActiveSession(t, parseHub)
	postLease(t, parseServer.URL, parseHub.Token(), apiLeaseRequest{Session: parseSessionID, Action: "acquire", Holder: "undo-agent"})

	// describe surfaces the new fields.
	parseAck := postCommand(t, parseServer.URL, parseHub.Token(), apiCommandRequest{Session: parseSessionID, Name: "bridge.describe"})
	if parseAck.OK == nil || !*parseAck.OK {
		t.Fatalf("describe ack not ok: %+v", parseAck.Error)
	}
	var parseDesc struct {
		PublishableTopics []string `json:"publishableTopics"`
	}
	if parseDecErr := json.Unmarshal(parseAck.Payload, &parseDesc); parseDecErr != nil {
		t.Fatalf("decode describe: %v", parseDecErr)
	}
	if !contains(parseDesc.PublishableTopics, "undo.saved") {
		t.Fatalf("describe omitted publishable topic; got %v", parseDesc.PublishableTopics)
	}

	// set-atom then undo round-trips the value.
	parseSet := postCommand(t, parseServer.URL, parseHub.Token(), apiCommandRequest{
		Session: parseSessionID, Name: "bridge.set-atom", LeaseHolder: "undo-agent",
		Payload: json.RawMessage(`{"id":"undo.mode","value":"edit"}`),
	})
	if parseSet.OK == nil || !*parseSet.OK {
		t.Fatalf("set-atom ack not ok: %+v", parseSet.Error)
	}
	parseUndo := postCommand(t, parseServer.URL, parseHub.Token(), apiCommandRequest{Session: parseSessionID, Name: "bridge.undo", LeaseHolder: "undo-agent"})
	if parseUndo.OK == nil || !*parseUndo.OK {
		t.Fatalf("undo ack not ok: %+v", parseUndo.Error)
	}
	parseSnap, parseSnapErr := state.GetSnapshot()
	if parseSnapErr != nil {
		t.Fatalf("read state: %v", parseSnapErr)
	}
	if parseGot := parseSnap["undo.mode"]; parseGot != "view" {
		t.Fatalf("undo did not restore prior value over the wire: got %#v want \"view\"", parseGot)
	}
}

func contains(parseList []string, parseWant string) bool {
	for _, parseItem := range parseList {
		if parseItem == parseWant {
			return true
		}
	}
	return false
}

func describeHasAtom(parseDesc describeResult, parseID string) bool {
	for _, parseAtom := range parseDesc.Atoms {
		if parseAtom.ID == parseID {
			return true
		}
	}
	return false
}

func describeHasCommand(parseDesc describeResult, parseName string) bool {
	for _, parseCmd := range parseDesc.Commands {
		if parseCmd == parseName {
			return true
		}
	}
	return false
}

func describeHasEvent(parseDesc describeResult, parseTopic string, parseWantSubs int) bool {
	for _, parseEvent := range parseDesc.Events {
		if parseEvent.Topic == parseTopic {
			return parseEvent.Subscribers == parseWantSubs
		}
	}
	return false
}
