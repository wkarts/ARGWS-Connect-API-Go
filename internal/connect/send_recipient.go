package connect

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	sqlite "github.com/mattn/go-sqlite3"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/types"
)

// Match the proven CLI 0.4.2 prepareExactRecipient contract. Both
// queries use the exact requested PN; the SDK must verify and persist
// the PN -> LID mapping. Do not substitute another phone, guess a digit,
// manually set a LID, or retry an actual send. The only canonicalization
// exception is a provider-confirmed Brazilian ninth-digit equivalence.
func resolveSendRecipient(ctx context.Context, requested types.JID,
	cached func(context.Context, types.JID) (types.JID, error),
	lookup func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error),
	userInfo func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error)) (types.JID, error) {
	if requested.Server != types.DefaultUserServer {
		return requested, nil
	}
	if requested.Device != 0 || requested.RawAgent != 0 || !phonePattern.MatchString(requested.User) || strings.HasPrefix(requested.User, "0") {
		return types.EmptyJID, bad("Invalid international recipient phone; no message was sent")
	}
	unconfirmed := func() (types.JID, error) {
		return types.EmptyJID, &ResponseError{422, "Recipient could not be confirmed on WhatsApp; no message was sent"}
	}
	validLID := func(j types.JID) bool {
		return !j.IsEmpty() && j.Server == types.HiddenUserServer && j.Device == 0 && j.RawAgent == 0
	}
	lid, err := cached(ctx, requested)
	if err != nil {
		return types.EmptyJID, classifySendFailure(err)
	}
	if !lid.IsEmpty() {
		if !validLID(lid) {
			return unconfirmed()
		}
		return requested, nil
	}
	rows, err := lookup(ctx, []string{"+" + requested.User})
	if err != nil {
		return types.EmptyJID, classifySendFailure(err)
	}
	if len(rows) != 1 || strings.TrimPrefix(rows[0].Query, "+") != requested.User || !rows[0].IsIn {
		return unconfirmed()
	}
	row := rows[0]
	pn := row.PhoneNumber
	if pn.IsEmpty() && row.JID.Server == types.DefaultUserServer {
		pn = row.JID
	}
	if pn != requested && !providerBrazilNinthDigit(requested, pn) {
		return unconfirmed()
	}
	expected := row.JID
	if expected.Server == types.DefaultUserServer {
		if expected != pn {
			return unconfirmed()
		}
		infos, err := userInfo(ctx, []types.JID{pn})
		if err != nil {
			return types.EmptyJID, classifySendFailure(err)
		}
		expected = infos[pn].LID
	}
	if !validLID(expected) {
		return unconfirmed()
	}
	confirmed, err := cached(ctx, pn)
	if err != nil {
		return types.EmptyJID, classifySendFailure(err)
	}
	if confirmed != expected {
		return unconfirmed()
	}
	return pn, nil
}

// Accept only the exact ninth-digit variant explicitly returned by the provider
// for the exact lookup query. Never manufacture or query an alternate number.
func providerBrazilNinthDigit(a, b types.JID) bool {
	if a.Server != types.DefaultUserServer || b.Server != types.DefaultUserServer || a.Device != 0 || b.Device != 0 || a.RawAgent != 0 || b.RawAgent != 0 {
		return false
	}
	x, y := a.User, b.User
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) != 12 || len(y) != 13 || !strings.HasPrefix(x, "55") || !phonePattern.MatchString(x) || !phonePattern.MatchString(y) {
		return false
	}
	return x[:4] == y[:4] && y[4] == '9' && x[4] >= '6' && x[4] <= '9' && x[4:] == y[5:]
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
	var sqliteFailure sqlite.Error
	var networkFailure net.Error
	switch {
	case errors.Is(err, ErrDisconnected), errors.Is(err, whatsmeow.ErrNotConnected), errors.Is(err, whatsmeow.ErrNotLoggedIn), errors.Is(err, socket.ErrSocketClosed), errors.Is(err, net.ErrClosed), errors.As(err, &disconnected):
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
	case errors.Is(err, whatsmeow.ErrRecipientADJID), errors.Is(err, whatsmeow.ErrUnknownServer):
		return &ResponseError{422, "Invalid WhatsApp recipient identity; no message was sent"}
	case errors.As(err, &sqliteFailure):
		switch sqliteFailure.Code {
		case sqlite.ErrBusy, sqlite.ErrLocked:
			return &ResponseError{503, "WhatsApp session store busy; check the instance and message status"}
		case sqlite.ErrFull:
			return &ResponseError{503, "WhatsApp session storage full; check the instance and message status"}
		default:
			return &ResponseError{503, "WhatsApp session storage failure; check the instance and message status"}
		}
	case errors.As(err, &networkFailure):
		if networkFailure.Timeout() {
			return &ResponseError{504, "WhatsApp request timed out; verify message status before retrying"}
		}
		return &ResponseError{502, "WhatsApp network failure; verify message status before retrying"}

	default:
		return &ResponseError{502, "WhatsApp send could not be confirmed; check the instance and message status before retrying"}
	}
}
