package connect

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestLocalMediaTemplateRESTAndCloud(t *testing.T) {
	s, f, _ := graphFixture(t)
	data := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 127, 255}
	id := graphMediaUploadFixture(t, s, data)
	def := `{"name":"photo","language":"pt_BR","components":[{"type":"HEADER","format":"IMAGE"},{"type":"BODY","text":"Olá {{1}}"},{"type":"FOOTER","text":"WW"}]}`
	b := want(t, s, "POST", "/localTemplate/create/one", "one-token", def, 201)
	if !bytes.Contains(b, []byte("native_media")) {
		t.Fatal("media model not identified")
	}
	args := `[{"type":"header","parameters":[{"type":"image","image":{"id":"` + id + `"}}]},{"type":"body","parameters":[{"type":"text","text":"Cliente"}]}]`
	rest := `{"number":"5511999997777","name":"photo","language":"pt_BR","version":1,"components":` + args + `}`
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", rest, 201)
	payload := `{"to":"5511999997777","type":"template","template":{"name":"photo","language":{"code":"pt_BR"},"components":` + args + `}}`
	graphPOST(t, s, "one-token", payload, 200)
	if len(f.ops) != 2 {
		t.Fatalf("want two sends got %v", f.ops)
	}
	for k, q := range f.sent {
		if f.ops[k] != "sendMedia" || q.MediaType != "image" || q.Caption != "Olá Cliente\n\nWW" || !bytes.Equal(q.Bytes, data) {
			t.Fatal("media delivery changed")
		}
	}
	graphPOST(t, s, "one-token", strings.Replace(payload, `"image":{"id":`, `"video":{"id":`, 1), 400)
	graphPOST(t, s, "one-token", strings.Replace(payload, id, "unknown", 1), 404)
	want(t, s, "POST", "/localTemplate/create/two", "two-token", def, 201)
	want(t, s, "POST", "/message/sendTemplate/two", "two-token", rest, 409) // disconnected; no media retrieval
	two, e := s.store.Get("two")
	if e != nil {
		t.Fatal(e)
	}
	other, e := s.engine(two)
	if e != nil {
		t.Fatal(e)
	}
	otherFake := other.(*fakeEngine)
	otherFake.mu.Lock()
	otherFake.state = "open"
	otherFake.mu.Unlock()
	want(t, s, "POST", "/message/sendTemplate/two", "two-token", rest, 404)
	if len(otherFake.ops) != 0 {
		t.Fatal("foreign media was sent")
	}
	if len(f.ops) != 2 {
		t.Fatal("invalid send reached provider")
	}
}

func TestTemplateMediaFormats(t *testing.T) {
	s, _, i := graphFixture(t)
	for _, tc := range []struct {
		format, mime, filename string
		data                   []byte
	}{
		{"VIDEO", "video/mp4", "fixture.mp4", []byte("synthetic video bytes")},
		{"DOCUMENT", "application/pdf", "fixture.pdf", []byte("%PDF-1.4 fixture")},
	} {
		t.Run(tc.format, func(t *testing.T) {
			kind := strings.ToLower(tc.format)
			m, e := graphNewMedia(i.ID, "fixture-"+kind, "upload", tc.filename, tc.mime, tc.data)
			if e != nil {
				t.Fatal(e)
			}
			if e = s.store.graphMediaInsert(m); e != nil {
				t.Fatal(e)
			}
			def, e := validateTemplate([]TemplateComponent{{Type: "HEADER", Format: tc.format}, {Type: "BODY", Text: "BODY"}})
			if e != nil {
				t.Fatal(e)
			}
			p := TemplateParameter{Type: kind}
			media := &TemplateMediaParameter{ID: m.ID}
			if kind == "video" {
				p.Video = media
			} else {
				p.Document = media
			}
			op, q, e := s.templateDelivery(context.Background(), i, LocalTemplate{Enabled: true, Components: def}, []TemplateArguments{{Type: "header", Parameters: []TemplateParameter{p}}}, Request{})
			if e != nil || op != "sendMedia" || q.MediaType != kind || q.MIME != tc.mime || q.Filename != tc.filename || !bytes.Equal(q.Bytes, tc.data) {
				t.Fatal("media delivery mismatch", e)
			}
		})
	}
}
