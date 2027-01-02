package connect

import (
	"context"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"time"
)

func nativeMessageAlias(ctx context.Context, c *whatsmeow.Client, j, proposed types.JID) types.JID {
	if c == nil || c.Store == nil || c.Store.LIDs == nil {
		return types.EmptyJID
	}
	j = j.ToNonAD()
	var alias types.JID
	var e error
	switch j.Server {
	case types.HiddenUserServer:
		alias, e = c.Store.LIDs.GetPNForLID(ctx, j)
		if e != nil || alias.Server != types.DefaultUserServer {
			return types.EmptyJID
		}
	case types.DefaultUserServer:
		if proposed.IsEmpty() || proposed.Server != types.HiddenUserServer {
			return types.EmptyJID
		}
		alias, e = c.Store.LIDs.GetLIDForPN(ctx, j)
		if e != nil || alias.Server != types.HiddenUserServer || alias.ToNonAD() != proposed.ToNonAD() {
			return types.EmptyJID
		}
	default:
		return types.EmptyJID
	}
	return alias.ToNonAD()
}
func nativeMessageAliases(ctx context.Context, c *whatsmeow.Client, src types.MessageSource, key Object) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if src.Chat.Server == types.GroupServer {
		if alt := nativeMessageAlias(ctx, c, src.Sender, src.SenderAlt); !alt.IsEmpty() {
			key["participantAlt"] = alt.String()
		}
		return
	}
	proposed := src.RecipientAlt
	if !src.IsFromMe && src.Chat.ToNonAD() == src.Sender.ToNonAD() {
		proposed = src.SenderAlt
	}
	if alt := nativeMessageAlias(ctx, c, src.Chat, proposed); !alt.IsEmpty() {
		key["remoteJidAlt"] = alt.String()
	}
}
