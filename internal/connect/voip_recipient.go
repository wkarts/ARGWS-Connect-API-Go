package connect

import (
	"context"
	"errors"

	"go.mau.fi/whatsmeow/types"
)

// Node's native call manager addresses the recipient's resolved LID, rather
// than the raw PN. The same exact-PN verification used for sending is needed
// before obtaining the LID; never guess an alternative number or send a
// second offer. A stored, authenticated mapping is checked again.
func resolveCallRecipient(ctx context.Context, requested types.JID,
	cached func(context.Context, types.JID) (types.JID, error),
	lookup func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error),
	userInfo func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error)) (types.JID, error) {
	if requested.IsEmpty() || requested.Device != 0 || requested.RawAgent != 0 ||
		(requested.Server != types.DefaultUserServer && requested.Server != types.HiddenUserServer) {
		return types.EmptyJID, &ResponseError{422, "Não foi possível confirmar a identidade do destinatário da chamada. Nenhuma chamada iniciada."}
	}
	if requested.Server == types.HiddenUserServer {
		return requested, nil
	}
	canonical, err := resolveSendRecipient(ctx, requested, cached, lookup, userInfo)
	if err != nil {
		return types.EmptyJID, safeCallPreparationError("recipient", err)
	}
	lid, err := cached(ctx, canonical)
	if err != nil {
		return types.EmptyJID, safeCallPreparationError("recipient", err)
	}
	if lid.IsEmpty() || lid.Server != types.HiddenUserServer || lid.Device != 0 || lid.RawAgent != 0 {
		return types.EmptyJID, &ResponseError{422, "Não foi possível confirmar o LID do destinatário da chamada. Nenhuma chamada iniciada."}
	}
	return lid, nil
}

// Only devices belonging to the exact resolved recipient may receive a call
// key. The SDK receives a single LID in its device query. An unexpected user
// means the whole offer must be refused, not silently partially sent.
func selectCallDevices(peer, own, ownLID types.JID, devices []types.JID) ([]types.JID, error) {
	seen := map[types.JID]bool{}
	out := make([]types.JID, 0, len(devices))
	for _, d := range devices {
		if d.ToNonAD() == own.ToNonAD() || (!ownLID.IsEmpty() && d.ToNonAD() == ownLID.ToNonAD()) {
			continue
		}
		if d.IsEmpty() || d.ToNonAD() != peer.ToNonAD() {
			return nil, errors.New("unexpected call device identity")
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if len(out) == 0 || len(out) > 100 {
		return nil, errors.New("call device resolution unavailable")
	}
	return out, nil
}

// Only fixed phase labels and transport-independent status are exposed.
// SDK messages can include addresses, credentials or protocol data.
func safeCallPreparationError(phase string, err error) error {
	kind := "preparação"
	switch phase {
	case "recipient":
		kind = "destinatário"
	case "devices":
		kind = "dispositivos"
	case "encryption":
		kind = "sessão de criptografia"
	case "identity":
		kind = "identidade do dispositivo"
	case "privacy":
		kind = "token de privacidade"
	case "offer":
		kind = "formato da chamada"
	}
	code := 502
	if safe, ok := classifySendFailure(err).(*ResponseError); ok {
		code = safe.Code
	}
	return &ResponseError{code, "Falha ao preparar " + kind + ". Nenhuma chamada iniciada."}
}
