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

func TestSendRecipientCanonicalPhone(t *testing.T) {
	ctx := context.Background()
	requested := types.NewJID("5511999990000", types.DefaultUserServer)
	canonical := types.NewJID("551199990000", types.DefaultUserServer)
	lid := types.NewJID("1234567890", types.HiddenUserServer)
	noCache := func(context.Context, types.JID) (types.JID, error) { return types.EmptyJID, nil }
	tests := []struct {
		name string
		rows []types.IsOnWhatsAppResponse
		want types.JID
	}{
		{"canonical phone from provider", []types.IsOnWhatsAppResponse{{Query: "+" + requested.User, JID: lid, PhoneNumber: canonical, IsIn: true}}, canonical},
		{"exact canonical LID", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: lid, IsIn: true}}, lid},
		{"exact phone with omitted query", []types.IsOnWhatsAppResponse{{JID: requested, IsIn: true}}, requested},
		{"not registered", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: requested}}, types.EmptyJID},
		{"unrelated response", []types.IsOnWhatsAppResponse{{Query: canonical.User, JID: lid, PhoneNumber: canonical, IsIn: true}}, types.EmptyJID},
		{"ambiguous response", []types.IsOnWhatsAppResponse{{Query: requested.User, JID: canonical, IsIn: true}, {Query: requested.User, JID: requested, IsIn: true}}, types.EmptyJID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := 0
			got, err := resolveSendRecipient(ctx, requested, noCache, func(_ context.Context, nums []string) ([]types.IsOnWhatsAppResponse, error) {
				n++
				if len(nums) != 1 || nums[0] != "+"+requested.User {
					t.Fatalf("must query exact requested number only")
				}
				return tt.rows, nil
			})
			if got != tt.want || (err != nil) != tt.want.IsEmpty() || n != 1 {
				t.Fatalf("recipient resolution mismatch: %v %v", got, err)
			}
		})
	}
	neverLookup := func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error) {
		t.Fatal("unnecessary lookup")
		return nil, nil
	}
	got, err := resolveSendRecipient(ctx, requested, func(context.Context, types.JID) (types.JID, error) { return lid, nil }, neverLookup)
	if got != requested || err != nil {
		t.Fatal("cached direct identity changed")
	}
	group := types.NewJID("1234567890", types.GroupServer)
	got, err = resolveSendRecipient(ctx, group, noCache, neverLookup)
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
