package connect

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestTemplateStudioGuidedDeliveryContract(t *testing.T) {
	s, f, _ := graphFixture(t)
	data := []byte{137, 80, 78, 71, 13, 10, 26, 10, 1, 2}
	id := graphMediaUploadFixture(t, s, data)
	definition := `{"name":"sample","language":"pt_BR","components":[{"type":"HEADER","format":"IMAGE"},{"type":"BODY","text":"Olá {{1}}"},{"type":"BUTTONS","buttons":[{"type":"QUICK_REPLY","text":"Confirmar"},{"type":"QUICK_REPLY","text":"Cancelar"}]}]}`
	want(t, s, "POST", "/localTemplate/create/one", "one-token", definition, 201)
	args := `[{"type":"body","parameters":[{"type":"text","text":"Ana"}]},{"type":"header","parameters":[{"type":"image","image":{"id":"` + id + `"}}]},{"type":"button","index":"0","sub_type":"quick_reply","parameters":[{"type":"payload","payload":"yes"}]},{"type":"button","index":"1","sub_type":"quick_reply","parameters":[{"type":"payload","payload":"no"}]}]`
	request := `{"name":"sample","language":"pt_BR","version":1,"number":"5511999997777","components":` + args + `}`
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", request, 201)
	if len(f.ops) != 1 || f.ops[0] != "sendButtons" || len(f.sent[0].Buttons) != 2 ||
		f.sent[0].TemplateLayout.Body != "Olá Ana" || !bytes.Equal(f.sent[0].Bytes, data) {
		t.Fatal("guided Studio argument contract changed")
	}
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", strings.Replace(request, `"payload":"no"`, `"payload":"yes"`, 1), 400)
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", strings.Replace(request, `"version":1`, `"version":2`, 1), 409)
	if len(f.ops) != 1 {
		t.Fatal("invalid or stale send reached transport")
	}
	// Template version and approval scope are read-only compatibility metadata.
	var stored Object
	b := want(t, s, "GET", "/localTemplate/find/one", "one-token", "", 200)
	if json.Unmarshal(b, &stored) != nil || len(objectArray(stored["data"])) < 1 {
		t.Fatal("catalog response unavailable")
	}
}
