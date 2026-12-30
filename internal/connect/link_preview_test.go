package connect

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

type previewTestTransport func(*http.Request) (*http.Response, error)

func (f previewTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func testPreviewResponse(r *http.Request, mime string, b []byte) *http.Response {
	return &http.Response{Request: r, StatusCode: 200, Header: http.Header{"Content-Type": []string{mime}}, Body: io.NopCloser(bytes.NewReader(b))}
}
func TestNativeLinkPreview(t *testing.T) {
	var requests []string
	imageBytes := new(bytes.Buffer)
	if e := jpeg.Encode(imageBytes, image.NewRGBA(image.Rect(0, 0, 10, 12)), nil); e != nil {
		t.Fatal(e)
	}
	client := &http.Client{Transport: previewTestTransport(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		if r.URL.Path == "/photo.jpg" {
			return testPreviewResponse(r, "image/jpeg", imageBytes.Bytes()), nil
		}
		return testPreviewResponse(r, "text/html; charset=utf-8", []byte(`<html><head><title>Ignored</title><meta property="og:title" content="Página &amp; Teste"><meta name="description" content="Texto de teste"><meta property="og:image" content="/photo.jpg"></head><body>Ignored</body></html>`)), nil
	})}
	ci := &waE2E.ContextInfo{MentionedJID: []string{"synthetic@s.whatsapp.net"}}
	text := "Veja (https://example.com/page)."
	m := buildPreviewText(context.Background(), Request{Text: text, LinkPreview: proto.Bool(true)}, ci, client).GetExtendedTextMessage()
	if m == nil || m.GetText() != text || m.GetMatchedText() != "https://example.com/page" || m.GetTitle() != "Página & Teste" || m.GetDescription() != "Texto de teste" || m.ContextInfo != ci || m.GetThumbnailWidth() != 10 || m.GetThumbnailHeight() != 12 || len(m.JPEGThumbnail) == 0 || len(requests) != 2 {
		t.Fatal("preview metadata, image, context, or original text incorrect")
	}
	// The Node provider default enables previews even without an explicit flag.
	requests = nil
	if m := buildPreviewText(context.Background(), Request{Text: text}, nil, client).GetExtendedTextMessage(); m == nil || m.GetTitle() == "" || len(requests) != 2 {
		t.Fatal("default preview missing")
	}
}
func TestNativeLinkPreviewOptOutAndFallback(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: previewTestTransport(func(r *http.Request) (*http.Response, error) { calls++; return nil, errors.New("offline fixture") })}
	for _, r := range []Request{{Text: "plain text"}, {Text: "https://example.com", LinkPreview: proto.Bool(false)}, {Text: "https://127.0.0.1"}, {Text: "http://169.254.169.254/"}, {Text: "https://intranet.internal/"}, {Text: "https://u:p@example.com"}, {Text: "https://example.com:8443/"}} {
		if got := buildPreviewText(context.Background(), r, nil, client).GetConversation(); got != r.Text {
			t.Fatal("normal text not preserved")
		}
	}
	if calls != 0 {
		t.Fatal("opt-out or disallowed URL attempted fetch")
	}
	r := Request{Text: "https://example.com", LinkPreview: proto.Bool(true)}
	if got := buildPreviewText(context.Background(), r, nil, client).GetConversation(); got != r.Text || calls != 1 {
		returnFailure(t)
	}
	ci := &waE2E.ContextInfo{StanzaID: proto.String("synthetic")}
	if got := buildPreviewText(context.Background(), r, ci, client).GetExtendedTextMessage(); got == nil || got.ContextInfo != ci || got.GetMatchedText() != "" {
		t.Fatal("quoted fallback changed")
	}
}
func returnFailure(t *testing.T) {
	t.Helper()
	t.Fatal("failed fetch did not fallback to original text exactly once")
}
func TestNativeLinkPreviewRejectsCrossHostAndLargeBody(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: previewTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return testPreviewResponse(r, "text/html", []byte(`<head><meta property="og:title" content="Verified"><meta property="og:image" content="https://other.example/secret"></head>`)), nil
	})}
	r := Request{Text: "https://example.com"}
	if got := buildPreviewText(context.Background(), r, nil, client).GetExtendedTextMessage(); got == nil || got.GetTitle() != "Verified" || len(got.JPEGThumbnail) != 0 || calls != 1 {
		t.Fatal("cross-host asset touched")
	}
	client.Transport = previewTestTransport(func(r *http.Request) (*http.Response, error) {
		return testPreviewResponse(r, "text/html", []byte(strings.Repeat("x", previewMaxHTML+1))), nil
	})
	if got := buildPreviewText(context.Background(), r, nil, client).GetConversation(); got != r.Text {
		t.Fatal("oversized preview accepted")
	}
	// Existing public-only transport revalidates redirected URL and prohibits host changes.
	req, _ := http.NewRequest("GET", "https://example.com", nil)
	next, _ := http.NewRequest("GET", "https://other.example", nil)
	if linkPreviewClient.CheckRedirect(next, []*http.Request{req}) == nil {
		t.Fatal("cross-host redirect permitted")
	}
}
