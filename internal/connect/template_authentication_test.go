package connect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestLocalAuthenticationCopyRESTAndCloud(t *testing.T) {
	s, f, _ := graphFixture(t)
	def := `{"name":"verification","language":"pt_BR","category":"AUTHENTICATION","components":[{"type":"BODY","add_security_recommendation":true},{"type":"FOOTER","code_expiration_minutes":5},{"type":"BUTTONS","buttons":[{"type":"OTP","otp_type":"COPY_CODE","text":"Copiar código"}]}]}`
	want(t, s, "POST", "/localTemplate/create/one", "one-token", def, 201)
	args := `[{"type":"body","parameters":[{"type":"text","text":"012345"}]},{"type":"button","sub_type":"url","index":"0","parameters":[{"type":"text","text":"012345"}]}]`
	rest := `{"number":"5511999997777","name":"verification","language":"pt_BR","version":1,"components":` + args + `}`
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", rest, 201)
	cloud := `{"to":"5511999997777","type":"template","template":{"name":"verification","language":{"code":"pt_BR"},"components":` + args + `}}`
	graphPOST(t, s, "one-token", cloud, 200)
	if len(f.sent) != 2 {
		t.Fatalf("expected two native operations, got %d", len(f.sent))
	}
	for k, q := range f.sent {
		if f.ops[k] != "sendButtons" {
			t.Fatal("authentication not native")
		}
		m, e := buildInteractive(context.Background(), nil, q, nil)
		if e != nil {
			t.Fatal(e)
		}
		n := m.GetViewOnceMessage().GetMessage().GetInteractiveMessage()
		if !strings.Contains(n.GetBody().GetText(), "012345") || !strings.Contains(n.GetBody().GetText(), "Não compartilhe") || n.GetFooter().GetText() != "Código válido por 5 min." {
			t.Fatal("authentication layout incorrect")
		}
		btn := n.GetNativeFlowMessage().GetButtons()
		if len(btn) != 1 || btn[0].GetName() != "cta_copy" {
			t.Fatal("copy button missing")
		}
		var p Object
		if json.Unmarshal([]byte(btn[0].GetButtonParamsJSON()), &p) != nil || str(p, "copy_code") != "012345" {
			t.Fatal("copy code changed")
		}
	}
	wrong := strings.Replace(cloud, `"index":"0","parameters":[{"type":"text","text":"012345"}]`, `"index":"0","parameters":[{"type":"text","text":"012346"}]`, 1)
	graphPOST(t, s, "one-token", wrong, 400)
	want(t, s, "POST", "/localTemplate/create/one", "one-token", strings.ReplaceAll(strings.ReplaceAll(def, "verification", "autofill"), "COPY_CODE", "ONE_TAP"), 400)
	want(t, s, "POST", "/localTemplate/create/one", "one-token", strings.ReplaceAll(strings.ReplaceAll(def, "verification", "expiration"), `"code_expiration_minutes":5`, `"code_expiration_minutes":91`), 400)
	if len(f.sent) != 2 {
		t.Fatal("invalid authentication reached transport")
	}
}
