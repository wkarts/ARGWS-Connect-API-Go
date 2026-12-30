package connect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

type miniFixtureEngine struct {
	fakeEngine
	fail bool
}

func (f *miniFixtureEngine) Send(_ context.Context, op string, r Request) (Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, op)
	f.sent = append(f.sent, r)
	if f.fail {
		return Message{}, errors.New("fixture uncertain transport")
	}
	return Message{Key: Object{"id": fmt.Sprintf("fixture-%d", len(f.sent)), "remoteJid": r.Number + "@s.whatsapp.net", "fromMe": true}, Message: json.RawMessage(`{"conversation":"fixture"}`), Timestamp: time.Now().Unix()}, nil
}
func (f *miniFixtureEngine) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.sent) }

func miniFixtureDefinition() MiniAppDefinition {
	return MiniAppDefinition{Code: "13456", Name: "Atendimento", Enabled: true, Start: "inicio", Nodes: []MiniAppNode{
		{ID: "inicio", Text: "Qual o serviço?", Options: []MiniAppOption{{ID: "sim", Label: "Seguir", Next: "final"}, {ID: "nao", Label: "Encerrar", Next: "cancel"}}},
		{ID: "final", Text: "Solicitação registrada", Action: "COMANDO_XYZ"},
		{ID: "cancel", Text: "Obrigado"},
	}}
}
func miniFixtureJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
func miniIncoming(peer, id string, body Object) Message {
	return Message{Key: Object{"id": id, "remoteJid": peer + "@s.whatsapp.net", "fromMe": false}, Message: json.RawMessage(miniFixtureJSON(body)), Timestamp: time.Now().Unix()}
}
func miniReply(peer, id, stanza, choice string) Message {
	return miniIncoming(peer, id, Object{"interactiveResponseMessage": Object{"contextInfo": Object{"stanzaID": stanza}, "nativeFlowResponseMessage": Object{"name": "quick_reply", "paramsJSON": miniFixtureJSON(Object{"id": choice})}}})
}
func miniAwait(t *testing.T, s *Server, instance, peer, state string) miniAppSession {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var x miniAppSession
	cfg, _, _ := s.store.miniSettings(instance)
	for time.Now().Before(deadline) {
		if _, e := s.store.miniLoad(instance, miniSessionKind, miniSlot(cfg, peer), &x); e == nil && x.State == state {
			return x
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("want mini-app %s got %s", state, x.State)
	return x
}

func TestMiniAppDefinitionAndNativeRequest(t *testing.T) {
	d := miniFixtureDefinition()
	if e := validateMiniDefinition(d); e != nil {
		t.Fatal(e)
	}
	for _, mutate := range []func(*MiniAppDefinition){
		func(d *MiniAppDefinition) { d.Code = "unsafe#" },
		func(d *MiniAppDefinition) { d.Nodes[0].Options[0].Next = "missing" },
		func(d *MiniAppDefinition) { d.Nodes[0].Options[0].Next = "inicio" },
		func(d *MiniAppDefinition) { d.Nodes = append(d.Nodes, MiniAppNode{ID: "orphan", Text: "Orphan"}) },
		func(d *MiniAppDefinition) { d.Nodes[0].Action = "x" },
		func(d *MiniAppDefinition) { d.Nodes[0].Options[1].ID = d.Nodes[0].Options[0].ID },
	} {
		x := miniFixtureDefinition()
		mutate(&x)
		if validateMiniDefinition(x) == nil {
			t.Fatal("invalid graph accepted")
		}
	}
	x := miniAppSession{Definition: d, ChoiceToken: "opaque-token", Peer: "5511999991234"}
	op, r := miniRequest(x, d.Nodes[0])
	if op != "sendButtons" {
		t.Fatal(op)
	}
	m, e := buildInteractive(context.Background(), nil, r, nil)
	if e != nil {
		t.Fatal(e)
	}
	buttons := m.GetViewOnceMessage().GetMessage().GetInteractiveMessage().GetNativeFlowMessage().GetButtons()
	if len(buttons) != 2 || buttons[0].GetName() != "quick_reply" || str(asObjectFromJSON(buttons[0].GetButtonParamsJSON()), "id") != "opaque-token:sim" {
		t.Fatal("native quick reply not built")
	}
	n := MiniAppNode{ID: "list", Text: "Escolher"}
	for _, id := range []string{"a", "b", "c", "d"} {
		n.Options = append(n.Options, MiniAppOption{ID: id, Label: id, Next: "final"})
	}
	op, r = miniRequest(x, n)
	if op != "sendList" {
		t.Fatal(op)
	}
	msg, e := buildList(r, nil)
	if e != nil || msg.GetListMessage().GetListType() != waE2E.ListMessage_SINGLE_SELECT || msg.GetListMessage().GetSections()[0].GetRows()[3].GetRowID() != "opaque-token:d" {
		t.Fatal("native list not built")
	}
}
func asObjectFromJSON(raw string) Object { var o Object; _ = json.Unmarshal([]byte(raw), &o); return o }

func TestMiniAppOptInVersionIsolationAndUncertain(t *testing.T) {
	fakes := map[string]*miniFixtureEngine{}
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		f := &miniFixtureEngine{fakeEngine: fakeEngine{state: "open", emit: emit}}
		fakes[i.Name] = f
		return f, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	i, _ := s.store.Get("one")
	j, _ := s.store.Get("two")
	const peer = "5511999991234"
	def := miniFixtureDefinition()
	want(t, s, "PUT", "/miniapps/one/definitions/13456", "one-token", miniFixtureJSON(def), 200)
	want(t, s, "GET", "/miniapps/one/definitions", "two-token", "", 401)
	want(t, s, "GET", "/miniapps/two/definitions/13456/1", "two-token", "", 404)
	want(t, s, "PUT", "/miniapps/one/definitions/13456", "one-token", miniFixtureJSON(def), 409)
	command := miniIncoming(peer, "activate", Object{"conversation": "#13456"})
	if s.miniappInput(i, command) {
		t.Fatal("activated without opt-in")
	}
	want(t, s, "PUT", "/miniapps/one/settings", "one-token", `{"enabled":true}`, 400)
	want(t, s, "PUT", "/miniapps/one/settings", "one-token", `{"enabled":true,"confirm":true}`, 200)
	if s.miniappInput(i, miniIncoming(peer, "normal", Object{"conversation": "Olá #13456"})) {
		t.Fatal("intercepted conversation")
	}
	old := command
	old.Timestamp -= 300
	if s.miniappInput(i, old) {
		t.Fatal("historical activation")
	}
	group := command
	group.Key = Object{"id": "g", "remoteJid": "123@g.us", "fromMe": false}
	if s.miniappInput(i, group) {
		t.Fatal("group activation")
	}
	if s.miniappInput(j, command) {
		t.Fatal("other instance activation")
	}
	// Real callback path: ordinary event is saved and the mini-app receives the command.
	s.event(i, Event{Name: "messages.upsert", Data: command, Message: &command})
	x := miniAwait(t, s, i.ID, peer, "waiting")
	if x.Definition.Version != 1 || x.Expected != "fixture-1" || x.ChoiceToken == "" {
		t.Fatal("no provider receipt")
	}
	if graph := graphWebhookContent("choice", asObjectFromJSON(string(miniReply(peer, "r", x.Expected, x.ChoiceToken+":sim").Message)), ""); str(asObject(graph["context"]), "id") != x.Expected {
		t.Fatal("webhook lost provider context")
	}
	ignoredCommand := miniIncoming(peer, "activate-while-waiting", Object{"conversation": "#13456"})
	if !s.miniappInput(i, ignoredCommand) {
		t.Fatal("second active command not scoped")
	}
	if !s.miniappInput(i, command) || fakes["one"].count() != 1 {
		t.Fatal("duplicate command triggered send")
	}
	def.Version = 1
	def.Nodes[1].Text = "Texto alterado"
	want(t, s, "PUT", "/miniapps/one/definitions/13456", "one-token", miniFixtureJSON(def), 200)
	rev := want(t, s, "GET", "/miniapps/one/definitions/13456/1", "one-token", "", 200)
	var versionOne MiniAppDefinition
	_ = json.Unmarshal(rev, &versionOne)
	if versionOne.Nodes[1].Text != "Solicitação registrada" {
		t.Fatal("revision not immutable")
	}
	choice := x.ChoiceToken + ":sim"
	for _, m := range []Message{
		miniReply("5511999991235", "other", x.Expected, choice),
		miniReply(peer, "wrong-ref", "unrelated-stanza", choice),
		miniReply(peer, "wrong-token", x.Expected, "fake:sim"),
	} {
		if s.miniappInput(i, m) {
			t.Fatal("unrelated response was consumed")
		}
	}
	r := miniReply(peer, "reply", x.Expected, choice)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() { defer wg.Done(); s.miniappInput(i, r) }()
	}
	wg.Wait()
	x = miniAwait(t, s, i.ID, peer, "completed")
	f := fakes["one"]
	f.mu.Lock()
	if len(f.sent) != 2 || f.sent[1].Text != "Solicitação registrada" {
		f.mu.Unlock()
		t.Fatal("duplicate or modified version sent")
	}
	f.fail = true
	f.mu.Unlock()
	cfg, _, _ := s.store.miniSettings(i.ID)
	if len(x.Choices) != 1 || x.Choices[0].Node != "inicio" || x.Choices[0].Option != "sim" {
		t.Fatal("choice results not retained")
	}
	if !s.miniappInput(i, ignoredCommand) || f.count() != 2 {
		t.Fatal("ignored active command replayed after completion")
	}
	if str(miniSessionPublic(x, cfg, s.miniappEpoch), "action") != "COMANDO_XYZ" {
		t.Fatal("terminal action not correlated")
	}
	if !s.miniappInput(i, r) {
		t.Fatal("duplicate response not consumed")
	}
	s.miniappInput(i, miniIncoming(peer, "activate-again", Object{"conversation": "#13456"}))
	x = miniAwait(t, s, i.ID, peer, "uncertain")
	if x.Definition.Version != 2 || f.count() != 3 {
		t.Fatal("latest activation failed")
	}
	// Uncertain receipt is not re-sent, even when a worker is called again.
	s.miniappWork(i.ID, miniSlot(cfg, peer))
	if f.count() != 3 {
		t.Fatal("uncertain send retried")
	}
	want(t, s, "PUT", "/miniapps/one/settings", "one-token", `{"enabled":false,"confirm":true}`, 200)
	if s.miniappInput(i, miniIncoming(peer, "activate-off", Object{"conversation": "#13456"})) {
		t.Fatal("disabled setting failed")
	}
}

func TestMiniAppAlphanumericCommandsExactAndCanonical(t *testing.T) {
	fakes := map[string]*miniFixtureEngine{}
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		f := &miniFixtureEngine{fakeEngine: fakeEngine{state: "open", emit: emit}}
		fakes[i.Name] = f
		return f, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	i, _ := s.store.Get("one")
	j, _ := s.store.Get("two")
	const peer = "5511999991234"
	d := MiniAppDefinition{Code: "ponto", Name: "PONTO", Enabled: false, Start: "inicio", Nodes: []MiniAppNode{
		{ID: "inicio", Text: "Registro de Ponto", Options: []MiniAppOption{{ID: "opcao_1", Label: "Registrar", Next: "fim"}}},
		{ID: "fim", Text: "Ponto registrado."},
	}}
	got := want(t, s, "PUT", "/miniapps/one/definitions/PONTO", "one-token", miniFixtureJSON(d), 200)
	var saved MiniAppDefinition
	if json.Unmarshal(got, &saved) != nil || saved.Code != "PONTO" || saved.Version != 1 || saved.Enabled {
		t.Fatalf("unexpected persisted definition: %s", got)
	}
	want(t, s, "PUT", "/miniapps/one/definitions/pOnTo", "one-token", miniFixtureJSON(d), 409)
	want(t, s, "GET", "/miniapps/one/definitions/ponto/1", "one-token", "", 200)
	want(t, s, "GET", "/miniapps/one/definitions/PONTO/ABC", "one-token", "", 400)
	want(t, s, "GET", "/miniapps/two/definitions/PONTO/1", "two-token", "", 404)
	want(t, s, "PUT", "/miniapps/one/definitions/OTHER", "one-token", miniFixtureJSON(d), 400)
	for _, code := range []string{"#PONTO", "PÔNTO", "PONTO 1", "PONTO-1", "PONTO_1", "ABCDEFGHIJKLMNOPQ", "K", ""} {
		invalid := d
		invalid.Code = code
		if validateMiniDefinition(invalid) == nil {
			t.Fatalf("invalid command accepted: %q", code)
		}
	}
	command := miniIncoming(peer, "disabled", Object{"conversation": "#PONTO"})
	if s.miniappInput(i, command) {
		t.Fatal("activated definition or instance without opt-in")
	}
	want(t, s, "PUT", "/miniapps/one/settings", "one-token", `{"enabled":true,"confirm":true}`, 200)
	if s.miniappInput(i, command) {
		t.Fatal("activated disabled definition")
	}
	saved.Enabled = true
	want(t, s, "PUT", "/miniapps/one/definitions/ponto", "one-token", miniFixtureJSON(saved), 200)
	for _, body := range []Object{
		{"conversation": "Olá #PONTO"}, {"conversation": "#PONTO "}, {"conversation": " #PONTO"},
		{"conversation": "#PONTO\n"}, {"conversation": "#PONTO1"}, {"conversation": "##PONTO"},
		{"conversation": "#PÔNTO"}, {"conversation": "#PONTO", "imageMessage": Object{}},
	} {
		if s.miniappInput(i, miniIncoming(peer, "unrelated", body)) {
			t.Fatalf("consumed unrelated message: %+v", body)
		}
	}
	command = miniIncoming(peer, "activate", Object{"extendedTextMessage": Object{"text": "#pOnTo"}})
	if s.miniappInput(j, command) {
		t.Fatal("activated other instance")
	}
	s.event(i, Event{Name: "messages.upsert", Data: command, Message: &command})
	x := miniAwait(t, s, i.ID, peer, "waiting")
	if x.Definition.Code != "PONTO" || x.Definition.Version != 2 || fakes["one"].count() != 1 {
		t.Fatal("canonical command did not activate the saved revision")
	}
	r := miniReply(peer, "reply", x.Expected, x.ChoiceToken+":opcao_1")
	if !s.miniappInput(i, r) {
		t.Fatal("option response not accepted")
	}
	x = miniAwait(t, s, i.ID, peer, "completed")
	if x.Node != "fim" || x.Steps != 2 || fakes["one"].count() != 2 {
		t.Fatal("terminal step not completed")
	}
	if !s.miniappInput(i, command) || fakes["one"].count() != 2 {
		t.Fatal("replay triggered a second session")
	}
	// A numeric command with leading zeros retains its identity.
	num := miniFixtureDefinition()
	num.Code = "0013"
	want(t, s, "PUT", "/miniapps/one/definitions/0013", "one-token", miniFixtureJSON(num), 200)
	if s.miniappInput(i, miniIncoming(peer, "wrong-numeric", Object{"conversation": "#13"})) {
		t.Fatal("numeric command changed leading zeros")
	}
	if !s.miniappInput(i, miniIncoming(peer, "numeric", Object{"conversation": "#0013"})) {
		t.Fatal("numeric command no longer matches")
	}
	x = miniAwait(t, s, i.ID, peer, "waiting")
	if x.Definition.Code != "0013" {
		t.Fatal("wrong numeric identity")
	}
}

// Optional real Editor -> Go HTTP API -> SQLite -> engine fixture acceptance.
// Requires the built Manager, Node and Playwright/Chromium. No external requests
// or real messaging are allowed by the browser fixture.
func TestMiniAppManagerBrowserIntegration(t *testing.T) {
	if os.Getenv("CONNECT_MINIAPP_BROWSER_TEST") != "1" {
		t.Skip("set CONNECT_MINIAPP_BROWSER_TEST=1 after building Manager to run Chromium integration")
	}
	dir, e := filepath.Abs("../../manager")
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("MANAGER_DIR", filepath.Join(dir, "dist"))
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	var f *miniFixtureEngine
	s, e := NewServer(t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		f = &miniFixtureEngine{fakeEngine: fakeEngine{state: "open", emit: emit}}
		return f, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "fixture", "fixture-miniapp-token")
	i, _ := s.store.Get("fixture")
	service := httptest.NewServer(s)
	defer service.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	run := exec.CommandContext(ctx, "node", filepath.Join(dir, "scripts", "integration-miniapps.cjs"), service.URL, adminKey)
	result, e := run.CombinedOutput()
	if e != nil {
		t.Fatalf("browser integration: %v\n%s", e, result)
	}
	t.Log(string(result))
	d, _, e := s.store.miniDefinition(i.ID, "PONTO")
	if e != nil || d.Version != 2 || !d.Enabled || d.Nodes[1].ID != "fim" || len(d.Nodes[1].Options) != 0 {
		t.Fatalf("browser definition not persisted: %+v %v", d, e)
	}
	cfg, _, e := s.store.miniSettings(i.ID)
	if e != nil || !cfg.Enabled {
		t.Fatal("instance not explicitly enabled")
	}
	const peer = "5511999991234"
	if s.miniappInput(i, miniIncoming(peer, "normal", Object{"conversation": "Olá #PONTO"})) {
		t.Fatal("normal text was intercepted")
	}
	command := miniIncoming(peer, "browser-created-command", Object{"conversation": "#ponto"})
	s.event(i, Event{Name: "messages.upsert", Data: command, Message: &command})
	x := miniAwait(t, s, i.ID, peer, "waiting")
	if x.Definition.Code != "PONTO" || x.Definition.Version != 2 || f.count() != 1 {
		t.Fatal("actual browser-created definition did not trigger")
	}
	if !s.miniappInput(i, miniReply(peer, "choice", x.Expected, x.ChoiceToken+":opcao_1")) {
		t.Fatal("browser-created option not accepted")
	}
	x = miniAwait(t, s, i.ID, peer, "completed")
	f.mu.Lock()
	defer f.mu.Unlock()
	if x.Node != "fim" || len(f.sent) != 2 || f.sent[1].Text != "Ponto registrado." {
		t.Fatal("browser-created terminal message did not complete")
	}
}
