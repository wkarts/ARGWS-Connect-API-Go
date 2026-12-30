package connect

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// Resolve a previously unknown phone using exactly the requested international
// number. WhatsApp may return its canonical phone/JID (e.g. Brazilian numbering)
// and LID mapping. Never try variants, add digits, or retry an actual send.
func resolveSendRecipient(ctx context.Context, requested types.JID,
	cached func(context.Context, types.JID) (types.JID, error),
	lookup func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error)) (types.JID, error) {
	if requested.Server != types.DefaultUserServer || requested.Device != 0 {
		return requested, nil
	}
	lid, err := cached(ctx, requested)
	if err != nil {
		return types.EmptyJID, classifySendFailure(err)
	}
	if !lid.IsEmpty() {
		return requested, nil
	}
	query := "+" + requested.User
	rows, err := lookup(ctx, []string{query})
	if err != nil {
		return types.EmptyJID, classifySendFailure(err)
	}
	var resolved types.JID
	for _, row := range rows {
		// Correlate only the exact query or an exact canonical phone if
		// the server omitted the query; never infer another recipient.
		rowQuery := strings.TrimPrefix(row.Query, "+")
		if rowQuery != requested.User && !(rowQuery == "" && (row.PhoneNumber == requested || row.JID == requested)) {
			continue
		}
		if !row.IsIn {
			continue
		}
		candidate := row.JID
		if row.PhoneNumber.Server == types.DefaultUserServer && !row.PhoneNumber.IsEmpty() {
			candidate = row.PhoneNumber
		}
		if candidate.IsEmpty() || candidate.Device != 0 || (candidate.Server != types.DefaultUserServer && candidate.Server != types.HiddenUserServer) {
			continue
		}
		if !resolved.IsEmpty() && resolved != candidate {
			return types.EmptyJID, conflict("Recipient identity is ambiguous; no message was sent")
		}
		resolved = candidate
	}
	if resolved.IsEmpty() {
		return types.EmptyJID, &ResponseError{422, "Recipient could not be confirmed on WhatsApp; no message was sent"}
	}
	return resolved, nil
}

// Safe details only: SDK errors can contain phone numbers, message IDs, raw
// protocol frames and keys. Never expose those in HTTP responses or logs.
func classifySendFailure(err error) error {
	if err == nil {
		return nil
	}
	var existing *ResponseError
	if errors.As(err, &existing) {
		return existing
	}
	var iq *whatsmeow.IQError
	var disconnected *whatsmeow.DisconnectedError
	switch {
	case errors.Is(err, ErrDisconnected), errors.Is(err, whatsmeow.ErrNotConnected), errors.Is(err, whatsmeow.ErrNotLoggedIn), errors.As(err, &disconnected):
		return &ResponseError{409, "WhatsApp connection unavailable; verify message status before retrying"}
	case errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp):
		return &ResponseError{422, "Recipient could not be confirmed on WhatsApp; no message was sent"}
	case errors.Is(err, whatsmeow.ErrNoSession):
		return &ResponseError{409, "Recipient Signal session unavailable; verify message status before retrying"}
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, whatsmeow.ErrMessageTimedOut), errors.Is(err, whatsmeow.ErrIQTimedOut):
		return &ResponseError{504, "WhatsApp request timed out; verify message status before retrying"}
	case errors.Is(err, whatsmeow.ErrIQRateOverLimit):
		return &ResponseError{429, "WhatsApp request rate limited; verify message status before retrying"}
	case errors.As(err, &iq) && iq.Code >= 400 && iq.Code <= 599:
		return &ResponseError{502, fmt.Sprintf("WhatsApp rejected the protocol request (code %d); verify message status before retrying", iq.Code)}
	case errors.Is(err, whatsmeow.ErrServerReturnedError):
		return &ResponseError{502, "WhatsApp rejected the message; verify message status before retrying"}
	default:
		return &ResponseError{502, "WhatsApp send could not be confirmed; check the instance and message status before retrying"}
	}
}
