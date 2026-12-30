package connect

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

func TestSendRecipientExactPhone(t *testing.T) {
	ctx := context.Background()
	requested := types.NewJID("5511999990000", types.DefaultUserServer)
	other := types.NewJID("551199990000", types.DefaultUserServer)
	lid := types.NewJID("1234567890", types.HiddenUserServer)
	cases := []struct {
		name   string
		rows   []types.IsOnWhatsAppResponse
		stored types.JID
		info   types.JID
		ok     bool
	}{
		{"exact PN/LID", []types.IsOnWhatsAppResponse{{Query: "+" + requested.User, JID: lid, PhoneNumber: requested, IsIn: true}}, lid, types.EmptyJID, true},
		{"exact PN fallback GetUserInfo", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: requested, IsIn: true}}, lid, lid, true},
		{"canonical PN differs", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: lid, PhoneNumber: other, IsIn: true}}, lid, types.EmptyJID, false},
		{"PN not confirmed", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: lid, IsIn: true}}, lid, types.EmptyJID, false},
		{"stored mapping mismatch", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: lid, PhoneNumber: requested, IsIn: true}}, types.EmptyJID, types.EmptyJID, false},
		{"query mismatch", []types.IsOnWhatsAppResponse{{Query: other.User, JID: lid, PhoneNumber: requested, IsIn: true}}, lid, types.EmptyJID, false},
		{"not registered", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: requested}}, types.EmptyJID, types.EmptyJID, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			n := 0
			got, err := resolveSendRecipient(ctx, requested, func(_ context.Context, pn types.JID) (types.JID, error) {
				if pn != requested {
					t.Fatal("PN changed")
				}
				n++
				if n == 1 {
					return types.EmptyJID, nil
				}
				return tt.stored, nil
			}, func(_ context.Context, nums []string) ([]types.IsOnWhatsAppResponse, error) {
				if len(nums) != 1 || nums[0] != "+"+requested.User {
					t.Fatal("lookup changed PN")
				}
				return tt.rows, nil
			}, func(_ context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error) {
				if len(jids) != 1 || jids[0] != requested {
					t.Fatal("userInfo changed PN")
				}
				return map[types.JID]types.UserInfo{requested: {LID: tt.info}}, nil
			})
			if tt.ok && (err != nil || got != requested) || !tt.ok && (err == nil || !got.IsEmpty()) {
				t.Fatalf("unexpected resolution: %v %v", got, err)
			}
		})
	}
	neverLookup := func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error) {
		t.Fatal("unnecessary lookup")
		return nil, nil
	}
	neverInfo := func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error) {
		t.Fatal("unnecessary user info")
		return nil, nil
	}
	got, err := resolveSendRecipient(ctx, requested, func(context.Context, types.JID) (types.JID, error) { return lid, nil }, neverLookup, neverInfo)
	if got != requested || err != nil {
		t.Fatal("cached identity changed")
	}
	group := types.NewJID("1234567890", types.GroupServer)
	got, err = resolveSendRecipient(ctx, group, func(context.Context, types.JID) (types.JID, error) {
		t.Fatal("unexpected cache")
		return types.EmptyJID, nil
	}, neverLookup, neverInfo)
	if got != group || err != nil {
		t.Fatal("group identity changed")
	}
}

func TestSendFailureDoesNotExposeProtocolData(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{fmt.Errorf("fixture-secret: %w", whatsmeow.ErrRecipientNotOnWhatsApp), 422},
		{fmt.Errorf("fixture-secret: %w", whatsmeow.ErrNoSession), 409},
		{fmt.Errorf("fixture-secret: %w", whatsmeow.ErrNotConnected), 409},
		{fmt.Errorf("fixture-secret: %w", whatsmeow.ErrMessageTimedOut), 504},
		{fmt.Errorf("fixture-secret: %w", whatsmeow.ErrIQRateOverLimit), 429},
		{&whatsmeow.IQError{Code: 503, Text: "fixture-secret"}, 502},
		{errors.New("fixture-secret"), 502},
	}
	for _, tt := range cases {
		got := classifySendFailure(tt.err)
		var response *ResponseError
		if !errors.As(got, &response) || response.Code != tt.code || strings.Contains(got.Error(), "fixture-secret") {
			t.Fatalf("unexpected safe classification %v", got)
		}
	}
}
