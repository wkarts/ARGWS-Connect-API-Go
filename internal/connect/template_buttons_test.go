package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"strings"
	"testing"
)

func TestLocalTemplateButtonsRESTAndCloud(t *testing.T) {
	s, f, _ := graphFixture(t)
	def := `{"name":"reply","language":"pt_BR","components":[{"type":"HEADER","format":"TEXT","text":"ATENÇÃO"},{"type":"BODY","text":"Olá {{1}}"},{"type":"FOOTER","text":"WW"},{"type":"BUTTONS","buttons":[{"type":"QUICK_REPLY","text":"Confirmar"}]}]}`
	want(t, s, "POST", "/localTemplate/create/one", "one-token", def, 201)
	args := `[{"type":"body","parameters":[{"type":"text","text":"Cliente"}]},{"type":"button","sub_type":"quick_reply","index":"0","parameters":[{"type":"payload","payload":"order-fixture"}]}]`
	rest := `{"number":"5511999997777","name":"reply","language":"pt_BR","version":1,"components":` + args + `}`
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", rest, 201)
	cloud := `{"to":"5511999997777","type":"template","template":{"name":"reply","language":{"code":"pt_BR"},"components":` + args + `}}`
	graphPOST(t, s, "one-token", cloud, 200)
	if len(f.ops) != 2 {
		t.Fatal(f.ops)
	}
	for index, q := range f.sent {
		if f.ops[index] != "sendButtons" || q.TemplateLayout == nil {
			t.Fatal("template not native interactive")
		}
		m, e := buildInteractive(context.Background(), nil, q, nil)
		if e != nil {
			t.Fatal(e)
		}
		n := m.GetViewOnceMessage().GetMessage().GetInteractiveMessage()
		if n.GetHeader().GetTitle() != "ATENÇÃO" || n.GetBody().GetText() != "Olá Cliente" || n.GetFooter().GetText() != "WW" {
			t.Fatal("native text components changed")
		}
		b := n.GetNativeFlowMessage().GetButtons()
		if len(b) != 1 || b[0].GetName() != "quick_reply" {
			t.Fatal("native reply missing")
		}
		var p Object
		if json.Unmarshal([]byte(b[0].GetButtonParamsJSON()), &p) != nil || str(p, "id") != "order-fixture" {
			t.Fatal("reply payload changed")
		}
	}
	graphPOST(t, s, "one-token", strings.Replace(cloud, `"index":"0"`, `"index":"1"`, 1), 400)
	graphPOST(t, s, "one-token", strings.Replace(cloud, `"payload":"order-fixture"`, `"payload":""`, 1), 400)
	if len(f.ops) != 2 {
		t.Fatal("invalid arguments reached transport")
	}
}
func TestTemplateCTASemantics(t *testing.T) {
	bs := []TemplateButton{{Type: "URL", Text: "Abrir", URL: "https://example.invalid/order/{{1}}"}, {Type: "PHONE_NUMBER", Text: "Ligar", PhoneNumber: "5511999997777"}, {Type: "COPY_CODE", Text: "Copiar"}}
	args := []TemplateArguments{{Type: "button", SubType: "url", Index: "0", Parameters: []TemplateParameter{{Type: "text", Text: "a/b?x=3"}}}, {Type: "button", SubType: "copy_code", Index: "2", Parameters: []TemplateParameter{{Type: "coupon_code", CouponCode: "FIXTURE"}}}}
	result, e := compileTemplateButtons(bs, args)
	if e != nil {
		t.Fatal(e)
	}
	if str(result[0], "url") != "https://example.invalid/order/a%2Fb%3Fx=3" || str(result[1], "phoneNumber") != "5511999997777" || str(result[2], "copyCode") != "FIXTURE" {
		t.Fatal(result)
	}
	if _, e = compileTemplateButtons(bs, args[:1]); e == nil {
		t.Fatal("missing code passed")
	}
	if _, e = compileTemplateButtons(bs, append(args, args[0])); e == nil {
		t.Fatal("duplicate index passed")
	}
	if _, e = templateButtonURL("https://example.invalid{{1}}", "evil"); e == nil {
		t.Fatal("authority variable passed")
	}
	if e = validateTemplateButtons([]TemplateButton{{Type: "QUICK_REPLY", Text: "R"}, {Type: "URL", Text: "U", URL: "https://example.invalid/"}}); e == nil {
		t.Fatal("unsupported mixing passed")
	}
}
func TestTemplateInteractiveMediaHeaderMapping(t *testing.T) {
	img := &waE2E.ImageMessage{}
	video := &waE2E.VideoMessage{}
	doc := &waE2E.DocumentMessage{}
	h, e := templateNativeMediaHeader("image", &waE2E.Message{ImageMessage: img})
	if e != nil || h.GetImageMessage() != img {
		t.Fatal(e)
	}
	h, e = templateNativeMediaHeader("video", &waE2E.Message{VideoMessage: video})
	if e != nil || h.GetVideoMessage() != video {
		t.Fatal(e)
	}
	h, e = templateNativeMediaHeader("document", &waE2E.Message{DocumentMessage: doc})
	if e != nil || h.GetDocumentMessage() != doc {
		t.Fatal(e)
	}
	if _, e = templateNativeMediaHeader("video", &waE2E.Message{ImageMessage: img}); e == nil {
		t.Fatal("wrong media fallback")
	}
}

func TestTemplateMediaAndButtonsCombined(t *testing.T) {
	s, f, _ := graphFixture(t)
	data := []byte{137, 80, 78, 71, 13, 10, 26, 10, 1, 2}
	id := graphMediaUploadFixture(t, s, data)
	def := `{"name":"both","language":"pt_BR","components":[{"type":"HEADER","format":"IMAGE"},{"type":"BODY","text":"Mensagem"},{"type":"FOOTER","text":"WW"},{"type":"BUTTONS","buttons":[{"type":"URL","text":"Abrir","url":"https://example.invalid/"}]}]}`
	want(t, s, "POST", "/localTemplate/create/one", "one-token", def, 201)
	args := `[{"type":"header","parameters":[{"type":"image","image":{"id":"` + id + `"}}]}]`
	payload := `{"number":"5511999997777","name":"both","language":"pt_BR","version":1,"components":` + args + `}`
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", payload, 201)
	if len(f.ops) != 1 || f.ops[0] != "sendButtons" {
		t.Fatal("media/button degraded")
	}
	q := f.sent[0]
	if q.TemplateLayout == nil || q.TemplateLayout.Body != "Mensagem" || q.TemplateLayout.Footer != "WW" || q.Caption != "" || q.MediaType != "image" || !bytes.Equal(q.Bytes, data) {
		t.Fatal("media and layout not preserved")
	}
}
