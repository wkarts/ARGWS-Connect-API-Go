package connect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeConfiguredResources(t *testing.T) {
	t.Setenv("S3_ENABLED", "false")
	t.Setenv("RABBITMQ_ENABLED", "false")
	if err := ProbeConfiguredResources(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodHead || r.URL.Path != "/fixture-bucket" || !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
			t.Error("not a signed read-only bucket probe")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("S3_ENABLED", "true")
	t.Setenv("S3_ENDPOINT", server.URL)
	t.Setenv("S3_ACCESS_KEY", "probe-key")
	t.Setenv("S3_SECRET_KEY", "synthetic-secret")
	t.Setenv("S3_BUCKET", "fixture-bucket")
	t.Setenv("S3_REGION", "us-east-1")
	t.Setenv("ALLOWED_PRIVATE_HOSTS", "127.0.0.1")
	if err := ProbeConfiguredResources(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("unexpected provider request count %d", calls)
	}
	t.Setenv("S3_ENABLED", "false")
	t.Setenv("RABBITMQ_ENABLED", "true")
	t.Setenv("RABBITMQ_URI", "unrecognized://secret")
	if err := ProbeConfiguredResources(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("invalid URI exposed or accepted")
	}
}
