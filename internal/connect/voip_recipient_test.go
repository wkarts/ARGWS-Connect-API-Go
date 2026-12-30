package connect

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connect-api-go/internal/voip"
	"go.mau.fi/whatsmeow/types"
)

func TestCallRecipientUsesVerifiedLID(t *testing.T) {
	ctx := context.Background()
	pn := types.NewJID("15550000000", types.DefaultUserServer)
	lid := types.NewJID("12345678901", types.HiddenUserServer)
	other := types.NewJID("15550000001", types.DefaultUserServer)
	for _, tt := range []struct {
		name string
		row  types.IsOnWhatsAppResponse
		want bool
	}{
		{"exact", types.IsOnWhatsAppResponse{Query: "+" + pn.User, PhoneNumber: pn, JID: lid, IsIn: true}, true},
		{"different-PN", types.IsOnWhatsAppResponse{Query: "+" + pn.User, PhoneNumber: other, JID: lid, IsIn: true}, false},
		{"not-registered", types.IsOnWhatsAppResponse{Query: "+" + pn.User, PhoneNumber: pn, JID: lid}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n := 0
			got, err := resolveCallRecipient(ctx, pn, func(_ context.Context, j types.JID) (types.JID, error) {
				if j != pn {
					t.Fatal("changed PN")
				}
				n++
				if n == 1 {
					return types.EmptyJID, nil
				}
				return lid, nil
			}, func(_ context.Context, q []string) ([]types.IsOnWhatsAppResponse, error) {
				if len(q) != 1 || q[0] != "+"+pn.User {
					t.Fatal("changed lookup")
				}
				return []types.IsOnWhatsAppResponse{tt.row}, nil
			}, func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error) {
				t.Fatal("unexpected lookup")
				return nil, nil
			})
			if tt.want {
				if err != nil || got != lid {
					t.Fatalf("wanted exact LID: %v %v", got, err)
				}
			} else if err == nil || !got.IsEmpty() {
				t.Fatal("accepted wrong identity")
			}
		})
	}
	if got, err := resolveCallRecipient(ctx, lid, nil, nil, nil); err != nil || got != lid {
		t.Fatal("explicit LID changed")
	}
	invalid := lid
	invalid.Device = 2
	if _, err := resolveCallRecipient(ctx, invalid, nil, nil, nil); err == nil {
		t.Fatal("accepted device as account")
	}
}

func TestCallDeviceScope(t *testing.T) {
	peer := types.NewJID("12345678901", types.HiddenUserServer)
	own := types.NewJID("15550000000", types.DefaultUserServer)
	ownLID := types.NewJID("12345678902", types.HiddenUserServer)
	d1 := peer
	d1.Device = 1
	d2 := peer
	d2.Device = 2
	mine := ownLID
	mine.Device = 4
	other := types.NewJID("12345678903", types.HiddenUserServer)
	other.Device = 2
	got, err := selectCallDevices(peer, own, ownLID, []types.JID{d1, mine, d2, d1})
	if err != nil || len(got) != 2 || got[0] != d1 || got[1] != d2 {
		t.Fatal("incorrect device projection")
	}
	if _, err = selectCallDevices(peer, own, ownLID, []types.JID{d1, other}); err == nil {
		t.Fatal("foreign device accepted")
	}
	if _, err = selectCallDevices(peer, own, ownLID, []types.JID{mine}); err == nil {
		t.Fatal("empty set accepted")
	}
}

func TestCallDiagnosticDistinguishesPreparationAndAck(t *testing.T) {
	err := safeCallPreparationError("encryption", errors.New("secret-address"))
	if strings.Contains(err.Error(), "secret-address") || !strings.Contains(err.Error(), "Nenhuma chamada iniciada") {
		t.Fatal("unsafe preparation message")
	}
	for _, tc := range []struct {
		err  error
		code int
		desc string
	}{
		{errOfferUncertain, 504, "confirmação"},
		{voip.ErrRelayAck, 502, "protocolo"},
		{voip.ErrRelayUnavailable, 503, "relay"},
		{errOfferCapacity, 429, "pendentes"},
	} {
		var response *ResponseError
		if got := sanitizedCallError(tc.err); !errors.As(got, &response) || response.Code != tc.code || !strings.Contains(got.Error(), tc.desc) {
			t.Fatalf("unexpected sanitized error %v", got)
		}
	}
}

func TestBrazilNinthDigitProviderCanonicalization(t *testing.T) {
	pn := types.NewJID("5575999999999", types.DefaultUserServer)
	canonical := types.NewJID("557599999999", types.DefaultUserServer)
	lid := types.NewJID("12345678901", types.HiddenUserServer)
	ctx := context.Background()
	for _, pair := range []struct {
		input, answer types.JID
		want          bool
	}{
		{pn, canonical, true}, {canonical, pn, true}, {pn, types.NewJID("557699999999", types.DefaultUserServer), false}, {pn, types.NewJID("557599999998", types.DefaultUserServer), false},
	} {
		lookupCount := 0
		cache := func(_ context.Context, j types.JID) (types.JID, error) {
			if j == pair.answer && lookupCount > 0 {
				return lid, nil
			}
			return types.EmptyJID, nil
		}
		lookup := func(_ context.Context, q []string) ([]types.IsOnWhatsAppResponse, error) {
			lookupCount++
			if len(q) != 1 || q[0] != "+"+pair.input.User {
				t.Fatal("alternate phone queried")
			}
			return []types.IsOnWhatsAppResponse{{Query: q[0], PhoneNumber: pair.answer, JID: lid, IsIn: true}}, nil
		}
		got, e := resolveCallRecipient(ctx, pair.input, cache, lookup, nil)
		if pair.want && (e != nil || got != lid) {
			t.Fatal("verified alias not accepted", e)
		}
		if !pair.want && (e == nil || !got.IsEmpty()) {
			t.Fatal("unrelated number accepted")
		}
		if lookupCount != 1 {
			t.Fatal("unexpected lookup count")
		}
	}
}
