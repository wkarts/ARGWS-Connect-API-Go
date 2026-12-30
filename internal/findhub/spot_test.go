package findhub

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"io"
	"net/http"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

type fakeSpotToken func(context.Context) (string, error)

func (f fakeSpotToken) SPOTServiceToken(ctx context.Context) (string, error) { return f(ctx) }

func spotFixture(t *testing.T) ([]byte, []byte) {
	t.Helper()
	shared := bytes.Repeat([]byte{7}, 32)
	owner := bytes.Repeat([]byte{42}, 32)
	block, err := aes.NewCipher(shared)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{9}, aead.NonceSize())
	encrypted := aead.Seal(nonce, nonce, owner, nil)
	meta := protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), encrypted)
	meta = protowire.AppendVarint(protowire.AppendTag(meta, 2, protowire.VarintType), 1)
	meta = protowire.AppendString(protowire.AppendTag(meta, 3, protowire.BytesType), "finder_hw")
	return shared, grpcFrame(protowire.AppendBytes(protowire.AppendTag(nil, 4, protowire.BytesType), meta))
}
func TestSpotOwnerKeyWireAndAuthorizedVerification(t *testing.T) {
	key, frame := spotFixture(t)
	token := fakeSpotToken(func(context.Context) (string, error) { return "fixture-only", nil })
	c, _ := NewSpotClient(token)
	c.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != spotEIDEndpoint || r.Header.Get("Authorization") != "Bearer fixture-only" || r.Header.Get("Content-Type") != "application/grpc" {
			return nil, errors.New("unexpected request")
		}
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		expected := []byte{0, 0, 0, 0, 13, 8, 255, 255, 255, 255, 255, 255, 255, 255, 255, 1, 16, 1}
		if !bytes.Equal(payload, expected) {
			t.Fatalf("wire mismatch: %x", payload)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/grpc"}}, Trailer: http.Header{"Grpc-Status": {"0"}}, Body: io.NopCloser(bytes.NewReader(frame))}, nil
	})
	if err := c.VerifyAuthorizedOwnerKey(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyAuthorizedOwnerKey(context.Background(), bytes.Repeat([]byte{8}, 32)); err == nil {
		t.Fatal("unrelated key verified")
	}
}
func TestSpotRejectsPartialOrUnconfirmedResponse(t *testing.T) {
	key, frame := spotFixture(t)
	for _, tc := range []struct {
		name   string
		body   []byte
		status string
	}{
		{"missing grpc status", frame, ""}, {"rejected grpc status", frame, "7"},
		{"truncated frame", frame[:len(frame)-1], "0"}, {"multiple frames", append(bytes.Clone(frame), frame...), "0"},
		{"compressed frame", append([]byte{1}, frame[1:]...), "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := NewSpotClient(fakeSpotToken(func(context.Context) (string, error) { return "fixture-only", nil }))
			c.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/grpc"}}, Trailer: http.Header{"Grpc-Status": {tc.status}}, Body: io.NopCloser(bytes.NewReader(tc.body))}, nil
			})
			if err := c.VerifyAuthorizedOwnerKey(context.Background(), key); err == nil {
				t.Fatal("invalid response verified")
			}
		})
	}
}
