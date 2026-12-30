package findhub

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// Wire contract from Connect|API Node.js protocol/spot.client.ts and
// protocol/findhub-proto.ts (4610f24de9156cb551bff8f6fd6ec6c92ce47df4).
// This internal component accepts only an already authorized account.
// It never acquires browser credentials or bypasses Google's unlock challenges.
const (
	spotEIDEndpoint = "https://spot-pa.googleapis.com/google.internal.spot.v1.SpotService/GetEidInfoForE2eeDevices"
	maxSpotResponse = 1 << 20
)

var errSpot = errors.New("Find Hub SPOT key verification unavailable")

type spotTokenSource interface {
	SPOTServiceToken(context.Context) (string, error)
}

func (a *AuthorizedAccount) SPOTServiceToken(ctx context.Context) (string, error) {
	return a.serviceToken(ctx, "spot", "com.google.android.gms")
}

type SpotClient struct {
	auth   spotTokenSource
	client *http.Client
}

func NewSpotClient(auth spotTokenSource) (*SpotClient, error) {
	if auth == nil {
		return nil, errSpot
	}
	return &SpotClient{auth: auth, client: &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errSpot },
	}}, nil
}

func encodeGetEIDInfoRequest() []byte {
	// int64 -1 is encoded as a ten-byte two's complement varint.
	b := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), ^uint64(0))
	return protowire.AppendVarint(protowire.AppendTag(b, 2, protowire.VarintType), 1)
}
func grpcFrame(payload []byte) []byte {
	frame := make([]byte, 5, 5+len(payload))
	binary.BigEndian.PutUint32(frame[1:], uint32(len(payload)))
	return append(frame, payload...)
}
func grpcSingleMessage(raw []byte) ([]byte, error) {
	if len(raw) < 5 || len(raw) > maxSpotResponse || raw[0] != 0 {
		return nil, errSpot
	}
	n := int(binary.BigEndian.Uint32(raw[1:5]))
	if n <= 0 || n != len(raw)-5 {
		return nil, errSpot
	}
	return raw[5:], nil
}

// EncryptedOwnerKey stays package-private, with no JSON projection or raw
// protocol logs. Verification operates exclusively on consented account keys.
type ownerKeyEnvelope struct {
	encrypted []byte
	version   uint64
	domain    string
}

func decodeOwnerKeyEnvelope(raw []byte) (ownerKeyEnvelope, error) {
	if len(raw) == 0 || len(raw) > maxSpotResponse {
		return ownerKeyEnvelope{}, errSpot
	}
	d := decoder{remaining: 4096}
	top := d.parse(raw)
	if len(top.repeated(4)) != 1 {
		return ownerKeyEnvelope{}, errSpot
	}
	meta := d.parse(top.data(4))
	key := meta.data(1)
	domain := d.str(meta, 3)
	if d.err != nil || len(meta.repeated(1)) != 1 || len(key) < 28 || len(key) > 256 || len(domain) > 128 {
		return ownerKeyEnvelope{}, errSpot
	}
	if domain != "" && domain != "finder_hw" {
		return ownerKeyEnvelope{}, errSpot
	}
	return ownerKeyEnvelope{encrypted: bytes.Clone(key), version: meta.number(2), domain: domain}, nil
}

// fetchOwnerKey requests only the one fixed SPOT operation. No redirect,
// compression, extra frames, absent status, or raw provider error is accepted.
func (c *SpotClient) fetchOwnerKey(ctx context.Context) (ownerKeyEnvelope, error) {
	if c == nil || c.auth == nil || c.client == nil {
		return ownerKeyEnvelope{}, errSpot
	}
	token, err := c.auth.SPOTServiceToken(ctx)
	if err != nil {
		return ownerKeyEnvelope{}, err
	}
	if !validOpaqueCredential(token) {
		return ownerKeyEnvelope{}, errSpot
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, spotEIDEndpoint, bytes.NewReader(grpcFrame(encodeGetEIDInfoRequest())))
	if err != nil {
		return ownerKeyEnvelope{}, errSpot
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	req.Header.Set("grpc-accept-encoding", "identity")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "com.google.android.gms/244433022 grpc-java-cronet/1.69.0-SNAPSHOT")
	resp, err := c.client.Do(req)
	if err != nil {
		return ownerKeyEnvelope{}, errSpot
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/grpc") {
		return ownerKeyEnvelope{}, errSpot
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSpotResponse+1))
	if err != nil {
		return ownerKeyEnvelope{}, errSpot
	}
	// Reading EOF makes HTTP/2 trailers available. Reject conflicting status.
	status := resp.Trailer.Get("grpc-status")
	if status == "" {
		status = resp.Header.Get("grpc-status")
	} else if headerStatus := resp.Header.Get("grpc-status"); headerStatus != "" && headerStatus != status {
		return ownerKeyEnvelope{}, errSpot
	}
	if status != "0" {
		return ownerKeyEnvelope{}, errSpot
	}
	raw, err := grpcSingleMessage(body)
	if err != nil {
		return ownerKeyEnvelope{}, err
	}
	return decodeOwnerKeyEnvelope(raw)
}

func decryptAuthorizedOwnerKey(sharedKey, encrypted []byte) ([]byte, error) {
	block, err := aes.NewCipher(sharedKey)
	if err != nil {
		return nil, errSpot
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(encrypted) < gcm.NonceSize()+gcm.Overhead() {
		return nil, errSpot
	}
	key, err := gcm.Open(nil, encrypted[:gcm.NonceSize()], encrypted[gcm.NonceSize():], nil)
	if err != nil || (len(key) != 16 && len(key) != 24 && len(key) != 32) {
		clear(key)
		return nil, errSpot
	}
	return key, nil
}

// VerifyAuthorizedOwnerKey validates a candidate explicitly supplied from
// an authorized unlock flow. The decoded key is wiped and is never returned
// to HTTP/UI callers. This does not create an account link or start tracking.
func (c *SpotClient) VerifyAuthorizedOwnerKey(ctx context.Context, sharedKey []byte) error {
	owner, err := c.fetchOwnerKey(ctx)
	if err != nil {
		return err
	}
	defer clear(owner.encrypted)
	key, err := decryptAuthorizedOwnerKey(sharedKey, owner.encrypted)
	if key != nil {
		clear(key)
	}
	return err
}
