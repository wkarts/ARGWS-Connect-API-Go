package findhub

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAuthorizedAccountServiceTokenContract(t *testing.T) {
	a, e := NewAuthorizedAccount(" OWNER@example.invalid ", "123456789", "opaque+fixture%token")
	if e != nil {
		t.Fatal(e)
	}
	var called int
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		called++
		if r.URL.String() != googleServiceAuthURL || r.Method != "POST" {
			t.Fatal("unexpected authorization destination")
		}
		if e := r.ParseForm(); e != nil {
			t.Fatal(e)
		}
		if r.Form.Get("Email") != "owner@example.invalid" || r.Form.Get("EncryptedPasswd") != "opaque+fixture%token" || r.Form.Get("androidId") != "123456789" || r.Form.Get("service") != "oauth2:https://www.googleapis.com/auth/android_device_manager" || r.Form.Get("app") != "com.google.android.apps.adm" || r.Form.Get("droidguard_results") != "" {
			t.Fatal("service contract mismatch")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("Email=owner@example.invalid\nAuth=short-lived-fixture\n"))}, nil
	})
	token, e := a.ADMServiceToken(context.Background())
	if e != nil || token != "short-lived-fixture" || called != 1 {
		t.Fatal("authorized token contract failed")
	}
}
func TestAccountFailuresDoNotLeakOrRetry(t *testing.T) {
	for _, tc := range []struct {
		body, want string
		status     int
	}{
		{"Error=NeedsBrowser\nErrorDetail=https://private.example/token\n", "interactive_auth_required", 200},
		{"Error=DeviceIntegrityRequired\nErrorMsg=secret fixture", "integrity_required", 200},
		{"Email=other@example.invalid\nAuth=secret-fixture", "account_mismatch", 200},
		{"Auth=x\nAuth=y", "invalid_response", 200},
		{"", "service_unavailable", 429},
		{"", "interactive_auth_required", 302},
	} {
		a, _ := NewAuthorizedAccount("owner@example.invalid", "123456789", "fixture")
		var calls int
		a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		token, e := a.ADMServiceToken(context.Background())
		failure, ok := e.(*AuthFailure)
		if !ok || failure.Code != tc.want || calls != 1 || token != "" || strings.Contains(e.Error(), "secret") || strings.Contains(e.Error(), "private.example") {
			t.Fatal("unsafe authorization response")
		}
	}
}
