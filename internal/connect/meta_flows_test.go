package connect

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"testing"
)

func TestMetaFlowScopedLifecycle(t *testing.T) {
	t.Setenv("META_BUSINESS_ENABLED", "true")
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, _ := setup(t)
	var mutations int
	var upload string
	s.metaRequest = func(_ context.Context, method, path, token, ct string, body io.Reader) (Object, error) {
		if token != "fixture-meta-access" {
			t.Fatal("wrong upstream credential")
		}
		switch {
		case strings.HasPrefix(path, "/12345678901?"):
			return Object{"id": "12345678901", "display_phone_number": "+55 11 99999-0000", "verified_name": "Fixture"}, nil
		case strings.HasPrefix(path, "/98765432101/phone_numbers"):
			return Object{"data": []any{Object{"id": "12345678901"}}}, nil
		case strings.HasPrefix(path, "/98765432101/flows?") && method == "GET":
			return Object{"data": []any{Object{"id": "44444444444", "name": "fixture", "status": "DRAFT"}}, "paging": Object{"cursors": Object{"after": "cursor-flow"}, "next": "https://graph.facebook.com/next?access_token=fixture-meta-access"}}, nil
		case path == "/98765432101/flows" && method == "POST":
			mutations++
			var data Object
			if e := json.NewDecoder(body).Decode(&data); e != nil {
				t.Fatal(e)
			}
			if str(data, "name") != "Cadastro" || data["publish"] != nil {
				t.Fatal("invalid create shape")
			}
			return Object{"id": "44444444444"}, nil
		case strings.HasPrefix(path, "/44444444444?") && method == "GET":
			return Object{"id": "44444444444", "status": "DRAFT"}, nil
		case path == "/44444444444/assets" && method == "POST":
			mutations++
			kind, params, e := mime.ParseMediaType(ct)
			if e != nil || kind != "multipart/form-data" {
				t.Fatal("wrong asset content type")
			}
			mr := multipart.NewReader(body, params["boundary"])
			values := map[string]string{}
			for {
				p, e := mr.NextPart()
				if e == io.EOF {
					break
				}
				if e != nil {
					t.Fatal(e)
				}
				b, e := io.ReadAll(p)
				if e != nil {
					t.Fatal(e)
				}
				values[p.FormName()] = string(b)
			}
			if values["name"] != "flow.json" || values["asset_type"] != "FLOW_JSON" || !json.Valid([]byte(values["file"])) {
				t.Fatal("wrong asset form")
			}
			upload = values["file"]
			return Object{"success": true, "validation_errors": []any{}}, nil
		case path == "/44444444444" && method == "POST":
			mutations++
			return Object{"success": true}, nil
		case path == "/44444444444/publish" && method == "POST":
			mutations++
			return Object{"success": true}, nil
		case path == "/44444444444/deprecate" && method == "POST":
			mutations++
			return Object{"success": true}, nil
		case path == "/44444444444" && method == "DELETE":
			mutations++
			return Object{"success": true}, nil
		default:
			t.Errorf("unexpected Flow fixture %s %s", method, path)
			return nil, ErrUnsupported
		}
	}
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"meta","integration":"WHATSAPP-BUSINESS","token":"local-meta-token","metaAccessToken":"fixture-meta-access","number":"12345678901","businessId":"98765432101"}`, 201)
	list := graphFixtureRequest(t, s, "GET", "/graph/v27.0/98765432101/flows", "local-meta-token", "", 200)
	if next := str(asObject(list["paging"]), "next"); strings.Contains(next, "fixture-meta-access") || !strings.Contains(next, "cursor-flow") {
		t.Fatal("unsafe Flow paging")
	}
	graphFixtureRequest(t, s, "GET", "/graph/v27.0/11111111111/flows", "local-meta-token", "", 401)
	want(t, s, "POST", "/meta/flows/create/meta", "local-meta-token", `{"name":"Cadastro","categories":["SIGN_UP"],"publish":true}`, 400)
	want(t, s, "POST", "/meta/flows/create/meta", "local-meta-token", `{"name":"Cadastro","categories":["SIGN_UP"],"clone_flow_id":"99999999999"}`, 404)
	if mutations != 0 {
		t.Fatal("failed Flow checks mutated provider")
	}
	want(t, s, "POST", "/meta/flows/create/meta", "local-meta-token", `{"name":"Cadastro","categories":["SIGN_UP"]}`, 201)
	want(t, s, "GET", "/meta/flows/get/meta/44444444444", "local-meta-token", "", 200)
	want(t, s, "PUT", "/meta/flows/edit/meta/44444444444", "local-meta-token", `{"name":"Cadastro atualizado"}`, 200)
	want(t, s, "POST", "/meta/flows/assets/meta/44444444444", "local-meta-token", `{"flow_json":{"version":"7.0","screens":[{"id":"FIRST","terminal":true,"layout":{"type":"SingleColumnLayout","children":[]}}]}}`, 200)
	if !strings.Contains(upload, "FIRST") {
		t.Fatal("Flow JSON not uploaded")
	}
	want(t, s, "POST", "/meta/flows/publish/meta/44444444444", "local-meta-token", `{}`, 400)
	want(t, s, "POST", "/meta/flows/publish/meta/44444444444", "local-meta-token", `{"confirm":true}`, 200)
	want(t, s, "POST", "/meta/flows/deprecate/meta/44444444444", "local-meta-token", `{"confirm":true}`, 200)
	want(t, s, "DELETE", "/meta/flows/delete/meta/99999999999", "local-meta-token", `{"confirm":true}`, 404)
	want(t, s, "DELETE", "/meta/flows/delete/meta/44444444444", "local-meta-token", `{"confirm":true}`, 200)
	if mutations != 6 {
		t.Fatalf("expected exactly 6 authorized mutations, got %d", mutations)
	}
}
