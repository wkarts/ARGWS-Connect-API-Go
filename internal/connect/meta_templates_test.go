package connect

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func graphFixtureRequest(t *testing.T, s *Server, method, path, token, body string, status int) Object {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
	}
	var v Object
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return v
}
func TestMetaTemplateGraphAndRESTComponents(t *testing.T) {
	t.Setenv("META_BUSINESS_ENABLED", "true")
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, _ := setup(t)
	var sent, created Object
	var sends int
	s.metaRequest = func(_ context.Context, method, path, token, ct string, body io.Reader) (Object, error) {
		if token != "fixture-meta-access" {
			t.Fatal("wrong upstream credential")
		}
		switch {
		case strings.HasPrefix(path, "/12345678901?"):
			return Object{"id": "12345678901", "display_phone_number": "+55 11 99999-0000", "verified_name": "Fixture"}, nil
		case strings.HasPrefix(path, "/98765432101/phone_numbers"):
			return Object{"data": []any{Object{"id": "12345678901"}}}, nil
		case path == "/12345678901/messages" && method == "POST":
			sends++
			if e := json.NewDecoder(body).Decode(&sent); e != nil {
				t.Fatal(e)
			}
			return Object{"messaging_product": "whatsapp", "contacts": []any{Object{"input": "5511999991234", "wa_id": "5511999991234"}}, "messages": []any{Object{"id": "wamid.template.fixture", "message_status": "held_for_quality_assessment"}}}, nil
		case strings.HasPrefix(path, "/98765432101/message_templates") && method == "GET":
			return Object{"data": []any{Object{"id": "44444444444", "name": "fixture", "status": "APPROVED"}}, "paging": Object{"cursors": Object{"after": "opaque-cursor"}, "next": "https://graph.facebook.com/v27.0/next?access_token=fixture-meta-access"}}, nil
		case path == "/98765432101/message_templates" && method == "POST":
			if e := json.NewDecoder(body).Decode(&created); e != nil {
				t.Fatal(e)
			}
			return Object{"id": "44444444444", "status": "PENDING", "category": "MARKETING"}, nil
		default:
			t.Errorf("unexpected Meta fixture %s %s", method, path)
			return nil, ErrUnsupported
		}
	}
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"meta","integration":"WHATSAPP-BUSINESS","token":"local-meta-token","metaAccessToken":"fixture-meta-access","number":"12345678901","businessId":"98765432101"}`, 201)
	path := "/graph/v27.0/12345678901/messages"
	pay := `{"messaging_product":"whatsapp","to":"5511999991234","type":"template","template":{"name":"fixture","language":{"code":"pt_BR"},"components":[{"type":"body","parameters":[{"type":"text","parameter_name":"customer","text":"Cliente"}]},{"type":"carousel","cards":[{"card_index":0,"components":[{"type":"header","parameters":[{"type":"image","image":{"id":"123456789"}}]}]}]},{"type":"button","sub_type":"flow","index":"0","parameters":[{"type":"action","action":{"flow_token":"fixture","flow_action_data":{"pedido":"1"}}}]}]}}`
	graphFixtureRequest(t, s, "POST", path, "wrong", pay, 401)
	if sends != 0 {
		t.Fatal("unauthorized provider request")
	}
	a := graphFixtureRequest(t, s, "POST", path, "local-meta-token", pay, 200)
	items := objectArray(a["messages"])
	if len(items) != 1 || str(asObject(items[0]), "message_status") != "held_for_quality_assessment" {
		t.Fatal("Meta receipt was not preserved")
	}
	if len(objectArray(asObject(sent["template"])["components"])) != 3 {
		t.Fatal("nested components stripped")
	}
	flow := `{"messaging_product":"whatsapp","to":"5511999991234","type":"interactive","interactive":{"type":"flow","body":{"text":"Cadastro"},"action":{"name":"flow","parameters":{"flow_message_version":"3","flow_id":"12345678901","flow_cta":"Abrir"}}}}`
	graphFixtureRequest(t, s, "POST", path, "local-meta-token", flow, 200)
	if str(asObject(sent["interactive"]), "type") != "flow" {
		t.Fatal("flow dropped")
	}
	list := graphFixtureRequest(t, s, "GET", "/graph/v27.0/98765432101/message_templates?limit=25", "local-meta-token", "", 200)
	next := str(asObject(list["paging"]), "next")
	if !strings.Contains(next, "opaque-cursor") || strings.Contains(next, "fixture-meta-access") {
		t.Fatal("unsafe or missing pagination")
	}
	graphFixtureRequest(t, s, "GET", "/graph/v27.0/11111111111/message_templates", "local-meta-token", "", 401)
	graphFixtureRequest(t, s, "GET", "/graph/v27.0/98765432101/message_templates?fields=business%7Baccess_token%7D", "local-meta-token", "", 400)
	want(t, s, "POST", "/template/create/meta", "local-meta-token", `{"name":"fixture","language":"pt_BR","category":"MARKETING","parameter_format":"NAMED","components":[{"type":"BODY","text":"Olá {{customer}}","example":{"body_text_named_params":[{"param_name":"customer","example":"Cliente"}]}},{"type":"BUTTONS","buttons":[{"type":"FLOW","text":"Abrir","flow_id":"12345678901"}]}]}`, 201)
	if str(created, "parameter_format") != "NAMED" || len(objectArray(created["components"])) != 2 {
		t.Fatal("official definition stripped")
	}
	want(t, s, "POST", "/template/create/meta", "local-meta-token", `{"name":"fixture","language":"pt_BR","category":"UTILITY","library_template_name":"fixture_library","library_template_body_inputs":{"example":["100"]}}`, 201)
	if str(created, "library_template_name") != "fixture_library" {
		t.Fatal("library template dropped")
	}
	want(t, s, "POST", "/template/create/meta", "local-meta-token", `{"name":"fixture","language":"pt_BR","category":"MARKETING","components":[],"optimization_spec":{"daily_budget":1}}`, 400)
	want(t, s, "POST", "/message/sendTemplate/meta", "local-meta-token", `{"number":"5511999991234","name":"fixture","language":"pt_BR","components":[{"type":"button","sub_type":"flow","index":"0","parameters":[{"type":"action","action":{"flow_token":"fixture"}}]}]}`, 201)
	if str(asObject(sent["template"]), "name") != "fixture" {
		t.Fatal("REST template missing")
	}
}
func TestGraphLocalTemplateListAndRender(t *testing.T) {
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, fakes := setup(t)
	create(t, s, "one", "one-token")
	i, _ := s.store.Get("one")
	if _, e := s.store.db.Exec("UPDATE instances SET number=? WHERE id=?", "5511999991234", i.ID); e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", "/instance/connect/one", "one-token", "", 200)
	fakes["one"].mu.Lock()
	fakes["one"].state = "open"
	fakes["one"].mu.Unlock()
	list := graphFixtureRequest(t, s, "GET", "/graph/v27.0/5511999991234/message_templates", "one-token", "", 200)
	if len(objectArray(list["data"])) == 0 {
		t.Fatal("local catalog missing")
	}
	pay := `{"messaging_product":"whatsapp","to":"5511999997777","type":"template","template":{"name":"hello","language":{"code":"pt_BR"}}}`
	graphFixtureRequest(t, s, "POST", "/graph/v27.0/5511999991234/messages", "one-token", pay, 200)
	graphFixtureRequest(t, s, "POST", "/graph/v27.0/5511999991234/messages", "one-token", strings.Replace(pay, "hello", "inexistent", 1), 404)
}
