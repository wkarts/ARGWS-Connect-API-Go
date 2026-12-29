package findhub

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type fakeToken func(context.Context) (string, error)

func (f fakeToken) ADMServiceToken(ctx context.Context) (string, error) { return f(ctx) }

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNovaCatalogueDiscoverySynthetic(t *testing.T) {
	var calls atomic.Int32
	c, _ := NewNovaClient(fakeToken(func(context.Context) (string, error) { return "fixture-only", nil }))
	c.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != novaCatalogueEndpoint || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture-only" {
			return nil, errors.New("unexpected request")
		}
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			return nil, e
		}
		d := decoder{remaining: 10}
		selector := Catalog(d.parse(d.parse(raw).data(1)).number(1))
		var status int
		var payload []byte
		switch selector {
		case CatalogSpot:
			status = 200
			payload = catalogueFixture("same-id", "Primary metadata", 100)
		case CatalogAndroid:
			status = 200
			payload = catalogueFixture("same-id", "Complementary metadata", 200)
		case CatalogAuto:
			status = 200
			payload = catalogueFixture("other-id", "Other metadata", 150)
		default:
			status = 503
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	})
	out, e := c.ListDevices(context.Background())
	if e != nil || calls.Load() != 5 || len(out.Devices) != 2 || len(out.Failures) != 2 {
		t.Fatalf("unexpected catalogue result: %v calls %d", e, calls.Load())
	}
	d := out.Devices[0]
	if d.GoogleDeviceID != "same-id" || d.Name != "Primary metadata" || d.ProviderResponseAt == nil || *d.ProviderResponseAt != "1970-01-01T00:03:20.000Z" {
		t.Fatal("SPOT precedence or newest timestamp lost")
	}
}
func TestNovaRateLimitAndAuthFailClosed(t *testing.T) {
	for _, status := range []int{401, 403, 429} {
		var calls atomic.Int32
		c, _ := NewNovaClient(fakeToken(func(context.Context) (string, error) { return "fixture-only", nil }))
		c.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("sensitive upstream response"))}, nil
		})
		result, e := c.ListDevices(context.Background())
		if e == nil || calls.Load() != 1 || len(result.Devices) != 0 || strings.Contains(e.Error(), "sensitive") {
			t.Fatal("authorization/rate limit failure not preserved")
		}
	}
	c, _ := NewNovaClient(fakeToken(func(context.Context) (string, error) { return "", errors.New("secret fixture") }))
	c.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("request without account authorization")
		return nil, nil
	})
	if _, e := c.ListDevices(context.Background()); e == nil || strings.Contains(e.Error(), "secret fixture") {
		t.Fatal("auth error was exposed")
	}
}
