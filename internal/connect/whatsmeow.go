package connect

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type WA struct {
	pgSession        *pgSessionBinding
	instanceID       string
	pendingProxy     string
	proxyConfigured  bool
	op               sync.Mutex
	mu               sync.RWMutex
	client           *whatsmeow.Client
	db               *sqlstore.Container
	ctx              context.Context
	cancel           context.CancelFunc
	qrCancel         context.CancelFunc
	connectionCancel context.CancelFunc
	connectionReason string
	qrAttempt        uint64
	qr               QR
	qrUntil          time.Time
	state            string
	generation       uint64
	emit             func(Event)
	closed           bool
	calls            map[string]types.BasicCallMeta
	offerAcks        *offerAckGate
	voipCalls        *waCallTracker
	callEvents       *callEventQueue
	nativeVoIP       bool
	settings         Object
}

var deviceRegistrationOnce sync.Once

// DeviceProps are global to the SDK. Set the display identity once before
// any client or reconnect can read it; per-instance mutations would race.
// PairPhone's Browser (OS) handshake argument remains protocol-valid.
func WhatsMeowFactory(dir string) Factory { return whatsMeowFactory(dir, nil) }
func whatsMeowFactory(dir string, pg *pgSessionStore) Factory {
	deviceRegistrationOnce.Do(func() {
		waStore.DeviceProps.Os = proto.String(DeviceName(os.Getenv("WHATSAPP_DEVICE_NAME")))
	})
	return func(i Instance, emit func(Event)) (Engine, error) {
		var db *sqlstore.Container
		var binding *pgSessionBinding
		var e error
		if pg != nil {
			db, binding, e = pg.open(i)
		} else {
			path := filepath.Join(dir, "sessions", i.ID)
			if e = os.MkdirAll(path, 0700); e != nil {
				return nil, e
			}
			dbPath := filepath.Join(path, "auth.db")
			db, e = sqlstore.New(context.Background(), "sqlite3", "file:"+dbPath+"?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000", nil)
			if e == nil {
				_ = os.Chmod(dbPath, 0600)
			}
		}
		if e != nil {
			return nil, e
		}
		ctx, cancel := context.WithCancel(context.Background())
		w := &WA{pgSession: binding, instanceID: i.ID, db: db, nativeVoIP: nativeVoIPConfigured(), ctx: ctx, cancel: cancel, emit: emit, state: "close", calls: map[string]types.BasicCallMeta{}, settings: Object{}}
		if w.VoIPEnabled() {
			w.callEvents = newCallEventQueue(emit)
		}
		if e = w.newClient(); e != nil {
			if w.callEvents != nil {
				w.callEvents.close()
			}
			cancel()
			db.Close()
			return nil, e
		}
		return w, nil
	}
}
func (w *WA) newClient() error {
	var dev *waStore.Device
	var e error
	if w.pgSession != nil {
		var devices []*waStore.Device
		devices, e = w.db.GetAllDevices(w.ctx)
		if e == nil {
			e = w.pgSession.validate(devices)
		}
		if e == nil {
			if len(devices) == 0 {
				dev = w.db.NewDevice()
			} else {
				dev = devices[0]
			}
		}
	} else {
		dev, e = w.db.GetFirstDevice(w.ctx)
	}
	if e != nil {
		return e
	}
	c := whatsmeow.NewClient(dev, nil)
	w.mu.Lock()
	w.generation++
	gen := w.generation
	if w.offerAcks != nil {
		w.offerAcks.close()
	}
	if w.voipCalls != nil {
		w.voipCalls.retire()
	}
	w.voipCalls = newWACallTracker()
	if w.callEvents != nil {
		w.voipCalls.observeEvent = w.callEvents.enqueue
	}
	if w.nativeVoIP {
		w.voipCalls.limit = effectiveNativeLimit(nativeVoIPLimit(), w.settings)
	}
	w.offerAcks = newOfferAckGate(w.ctx, 8)
	w.client = c
	w.qr = QR{}
	w.qrUntil = time.Time{}
	w.connectionReason = ""
	w.qrAttempt++
	w.state = "close"
	w.calls = map[string]types.BasicCallMeta{}
	w.mu.Unlock()
	c.AddEventHandler(func(e any) { w.handle(c, gen, e) })
	return nil
}
func (w *WA) handle(c *whatsmeow.Client, gen uint64, e any) {
	w.mu.RLock()
	ok := gen == w.generation && !w.closed
	tracker := w.voipCalls
	w.mu.RUnlock()
	if !ok {
		return
	}
	switch v := e.(type) {
	case *events.PairSuccess:
		if w.pgSession != nil && c.Store.ID != nil {
			if e := w.pgSession.pin(c.Store.ID.String()); e != nil {
				w.setConnectionFailure("session-binding-failed")
				go c.Disconnect()
			}
		}
	case *events.Connected:
		if w.pgSession != nil {
			if c.Store.ID == nil || w.pgSession.pin(c.Store.ID.String()) != nil {
				w.setConnectionFailure("session-binding-failed")
				go c.Disconnect()
				return
			}
		}
		if w.setting("alwaysOnline") {
			ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
			_ = c.SendPresence(ctx, types.PresenceAvailable)
			cancel()
		}
		jid, name := w.Identity()
		w.setState("open")
		w.emit(Event{Name: "connection.update", Data: Object{"state": "open"}, OwnerJID: jid, ProfileName: name})
	case *events.PairError:
		w.setConnectionFailure("pairing-failed")
	case *events.ClientOutdated:
		w.setConnectionFailure("client-outdated")
	case *events.StreamReplaced:
		w.setConnectionFailure("stream-replaced")
	case *events.ConnectFailure:
		w.setConnectionFailure("connect-failed")
	case *events.TemporaryBan:
		w.setConnectionFailure("temporary-ban")
	case *events.Disconnected:
		if tracker != nil {
			tracker.reset()
		}
		w.setState("close")
		w.emit(Event{Name: "connection.update", Data: Object{"state": "close"}})
	case *events.LoggedOut:
		if w.pgSession != nil {
			_ = w.pgSession.clearAfterLogout(w.db)
		}
		if tracker != nil {
			tracker.reset()
		}
		w.setConnectionFailure("logged-out")
	case *events.CallOffer:
		if tracker != nil && !w.setting("rejectCall") && v.Data != nil && v.GroupJID.IsEmpty() {
			ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
			alt := verifiedCallAlias(ctx, c, v.BasicCallMeta)
			cancel()
			entry, _ := tracker.incoming(v.BasicCallMeta, v.Data, alt)
			if w.callEvents != nil && (entry != nil || tracker.hasCall(v.CallID)) {
				return
			}
		}
		w.mu.Lock()
		if w.closed || w.generation != gen {
			w.mu.Unlock()
			return
		}
		w.calls[v.CallID] = v.BasicCallMeta
		w.mu.Unlock()
		w.emit(Event{Name: "call", Data: Object{"id": v.CallID, "from": v.From.String(), "status": "offer", "timestamp": v.Timestamp.Unix()}})
		if w.setting("rejectCall") {
			ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
			if err := c.RejectCall(ctx, v.From, v.CallID); err == nil {
				w.mu.Lock()
				delete(w.calls, v.CallID)
				w.mu.Unlock()
				w.emit(Event{Name: "call", Data: Object{"id": v.CallID, "from": v.From.String(), "status": "rejected"}})
				if text := w.settingText("msgCall"); text != "" && v.GroupJID.IsEmpty() {
					r, e := c.SendMessage(ctx, v.From.ToNonAD(), &waE2E.Message{Conversation: proto.String(text)})
					if e == nil {
						m, e := messageObject(r.ID, v.From.String(), true, r.Sender.String(), r.Timestamp, &waE2E.Message{Conversation: proto.String(text)})
						if e == nil {
							w.emit(Event{Name: "send.message", Data: m, Message: &m})
						}
					}
				}
			}
			cancel()
		}
	case *events.CallPreAccept:
		if tracker != nil {
			if w.verifyCallEventDevice(c, tracker, v.BasicCallMeta) && tracker.observe("preaccept", v.BasicCallMeta) {
				w.callPhase(v.CallID, "remote-preaccept", nil)
				w.sendInitialSignal(c, tracker, v.CallID)
			}
		}
	case *events.CallAccept:
		if tracker != nil {
			if w.verifyCallEventDevice(c, tracker, v.BasicCallMeta) && tracker.observeAccept(v.BasicCallMeta, v.Data) {
				w.callPhase(v.CallID, "remote-accept", nil)
				w.maybeStartNativeOutgoingMedia(c, tracker, v.CallID)
			} else {
				companion := false
				if c != nil && c.Store != nil {
					companion = tracker.observeOwnCompanionAccept(v.BasicCallMeta, c.Store.GetJID(), c.Store.GetLID())
				}
				if !companion && tracker.hasCall(v.CallID) {
					w.callPhase(v.CallID, "remote-accept-unmatched", errors.New("unmatched call accept"))
				}
			}
		}
	case *events.CallTransport:
		if tracker != nil {
			tracker.observeIncomingRelay(v.BasicCallMeta, v.Data)
			tracker.observe("transport", v.BasicCallMeta)
		}
	case *events.CallRelayLatency:
		if tracker != nil {
			tracker.observeIncomingRelay(v.BasicCallMeta, v.Data)
			tracker.observe("relaylatency", v.BasicCallMeta)
		}
	case *events.CallReject:
		if tracker != nil {
			reason := ""
			if v.Data != nil {
				reason, _ = v.Data.Attrs["reason"].(string)
			}
			event := "reject"
			if reason == "busy" || reason == "unavailable" {
				event = "reject-" + reason
			}
			if w.verifyCallEventDevice(c, tracker, v.BasicCallMeta) && tracker.observe(event, v.BasicCallMeta) {
				w.callRejectReason(v.CallID, reason)
			}

		}
	case *events.CallTerminate:
		if tracker != nil {
			if w.verifyCallEventDevice(c, tracker, v.BasicCallMeta) && tracker.observe("terminate", v.BasicCallMeta) {
				w.remoteTerminateDiagnostic(v.CallID, v.Reason)
			}
		}
		w.mu.Lock()
		if w.closed || w.generation != gen {
			w.mu.Unlock()
			return
		}
		_, legacy := w.calls[v.CallID]
		delete(w.calls, v.CallID)
		w.mu.Unlock()
		if w.callEvents == nil || legacy {
			w.emit(Event{Name: "call", Data: Object{"id": v.CallID, "from": v.From.String(), "status": "terminated", "reason": v.Reason}})
		}
	case *events.LabelEdit:
		if v.Action != nil {
			w.emit(Event{Name: "labels.edit", Data: Object{"id": v.LabelID, "name": v.Action.GetName(), "color": v.Action.GetColor(), "predefinedId": v.Action.GetPredefinedID(), "deleted": v.Action.GetDeleted()}})
		}
	case *events.LabelAssociationChat:
		if v.Action != nil {
			w.emit(Event{Name: "labels.association", Data: Object{"labelId": v.LabelID, "remoteJid": v.JID.String(), "labeled": v.Action.GetLabeled()}})
		}
	case *events.HistorySync:
		if w.setting("syncFullHistory") && v.Data != nil {
			batch := []Message{}
			for _, conv := range v.Data.GetConversations() {
				j, e := types.ParseJID(conv.GetID())
				if e != nil {
					continue
				}
				for _, item := range conv.GetMessages() {
					m, e := c.ParseWebMessage(j, item.GetMessage())
					if e != nil {
						continue
					}
					o, e := messageObject(m.Info.ID, m.Info.Chat.String(), m.Info.IsFromMe, m.Info.Sender.String(), m.Info.Timestamp, m.Message)
					if e != nil {
						continue
					}
					o.PushName = m.Info.PushName
					batch = append(batch, o)
					if len(batch) >= 100 {
						w.emit(Event{Name: "messages.set", Data: batch})
						batch = []Message{}
					}
				}
			}
			if len(batch) > 0 {
				w.emit(Event{Name: "messages.set", Data: batch})
			}
		}
	case *events.Message:
		if !v.Info.IsFromMe && (w.setting("readMessages") && v.Info.Chat != types.StatusBroadcastJID || w.setting("readStatus") && v.Info.Chat == types.StatusBroadcastJID) && !(w.setting("groupsIgnore") && v.Info.Chat.Server == types.GroupServer) {
			ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
			_ = c.MarkRead(ctx, []types.MessageID{v.Info.ID}, time.Now(), v.Info.Chat, v.Info.Sender)
			cancel()
		}
		m, e := messageObject(v.Info.ID, v.Info.Chat.String(), v.Info.IsFromMe, v.Info.Sender.String(), v.Info.Timestamp, v.Message)
		if e == nil {
			m.PushName = v.Info.PushName
			nativeMessageAliases(w.ctx, c, v.Info.MessageSource, m.Key)
			w.emit(Event{Name: "messages.upsert", Data: m, Message: &m})
		}
	case *events.Receipt:
		updates := []Object{}
		status := ""
		switch v.Type {
		case types.ReceiptTypeDelivered:
			status = "DELIVERY_ACK"
		case types.ReceiptTypeRead:
			status = "READ"
		case types.ReceiptTypePlayed:
			status = "PLAYED"
		}
		if status == "" {
			return
		}
		key := Object{"remoteJid": v.Chat.String()}
		if v.Chat.Server == types.GroupServer {
			key["participant"] = v.Sender.String()
		}
		nativeMessageAliases(w.ctx, c, v.MessageSource, key)
		for _, id := range v.MessageIDs {
			k := Object{"id": id}
			for field, value := range key {
				k[field] = value
			}
			updates = append(updates, Object{"key": k, "update": Object{"status": status, "participant": v.Sender.String(), "timestamp": v.Timestamp.Unix()}})
		}
		w.emit(Event{Name: "messages.update", Data: updates})
	}
}
func (w *WA) setState(s string) {
	w.mu.Lock()
	w.state = s
	if s == "open" || s == "connecting" {
		w.connectionReason = ""
	}
	if s == "open" || s == "close" {
		w.qr = QR{}
		w.qrUntil = time.Time{}
	}
	w.mu.Unlock()
}
func (w *WA) setConnectionFailure(reason string) {
	w.mu.Lock()
	w.state = "close"
	w.qr = QR{}
	w.qrUntil = time.Time{}
	w.connectionReason = reason
	w.mu.Unlock()
	w.emit(Event{Name: "connection.update", Data: Object{"state": "close", "reason": reason}})
}
func (w *WA) ConnectionReason() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.connectionReason
}
func (w *WA) PairingSnapshot() (QR, string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed || (w.client != nil && w.client.IsLoggedIn()) {
		return QR{}, ""
	}
	if time.Now().Before(w.qrUntil) {
		return w.qr, w.connectionReason
	}
	return QR{}, w.connectionReason
}

// Serialized by w.op, like Connect, Restart and Logout.
func (w *WA) startConnection(request context.Context, c *whatsmeow.Client) error {
	if w.connectionCancel != nil {
		w.connectionCancel()
		w.connectionCancel = nil
	}
	cancel, err := connectWithSessionContext(request, w.ctx, c.ConnectContext)
	if err != nil {
		c.Disconnect()
		return err
	}
	w.connectionCancel = cancel
	return nil
}
func (w *WA) cancelConnection() {
	if w.connectionCancel != nil {
		w.connectionCancel()
		w.connectionCancel = nil
	}
}
func (w *WA) State() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.state == "open" && w.client != nil && w.client.IsLoggedIn() && w.client.IsConnected() {
		return "open"
	}
	if w.state == "open" {
		return "close"
	}
	return w.state
}
func (w *WA) Identity() (string, string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.client == nil || w.client.Store.ID == nil {
		return "", ""
	}
	return w.client.Store.ID.String(), w.client.Store.PushName
}
func (w *WA) registered() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.client != nil && w.client.Store.ID != nil
}
func (w *WA) Connect(ctx context.Context, phone string) (QR, error) {
	w.op.Lock()
	defer w.op.Unlock()
	if w.closed {
		return QR{}, ErrDisconnected
	}
	c := w.client
	if c.IsLoggedIn() {
		return QR{}, nil
	}
	if c.Store.ID != nil {
		w.setState("connecting")
		if !c.IsConnected() {
			if e := w.applyProxy(); e != nil {
				return QR{}, e
			}
			if e := w.startConnection(ctx, c); e != nil {
				w.setConnectionFailure("connect-failed")
				return QR{}, e
			}
		}
		return QR{}, nil
	}
	// Unregistered sessions create a fresh QR challenge if none is still active.
	w.mu.RLock()
	current := w.qr
	expires := w.qrUntil
	w.mu.RUnlock()
	if phone == "" && current.Code != "" && time.Now().Before(expires) && c.IsConnected() {
		return current, nil
	}
	if w.qrCancel != nil {
		w.qrCancel()
		w.qrCancel = nil
	}
	if c.IsConnected() {
		c.Disconnect()
	}
	w.cancelConnection()
	if e := w.applyProxy(); e != nil {
		return QR{}, e
	}
	channelCtx, cancel := context.WithCancel(w.ctx)
	w.qrCancel = cancel
	w.mu.Lock()
	w.qrAttempt++
	attempt := w.qrAttempt
	w.qr = QR{}
	w.qrUntil = time.Time{}
	w.mu.Unlock()
	ch, e := c.GetQRChannel(channelCtx)
	if e != nil {
		cancel()
		return QR{}, e
	}
	w.setState("connecting")
	if e = w.startConnection(ctx, c); e != nil {
		cancel()
		w.setConnectionFailure("connect-failed")
		return QR{}, e
	}
	ready := make(chan struct{}, 1)
	go func() {
		for item := range ch {
			if channelCtx.Err() != nil {
				return
			}
			switch item.Event {
			case whatsmeow.QRChannelEventCode:
				png, e := qrcode.Encode(item.Code, qrcode.Medium, 240)
				if e != nil {
					continue
				}
				w.mu.Lock()
				if w.qrAttempt != attempt || channelCtx.Err() != nil {
					w.mu.Unlock()
					return
				}
				w.qr.Count++
				q := QR{Code: item.Code, Base64: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), Count: w.qr.Count}
				w.qr = q
				w.qrUntil = time.Now().Add(item.Timeout)
				w.mu.Unlock()
				select {
				case ready <- struct{}{}:
				default:
				}
				w.emit(Event{Name: "qrcode.updated", Data: Object{"qrcode": q}})
			case "success":
				w.mu.Lock()
				if w.qrAttempt != attempt || channelCtx.Err() != nil {
					w.mu.Unlock()
					return
				}
				w.qr = QR{}
				w.qrUntil = time.Time{}
				w.mu.Unlock()
			case "timeout", "error", "err-client-outdated", "err-unexpected-state", "err-scanned-without-multidevice":
				reason := "pairing-failed"
				switch item.Event {
				case "timeout":
					reason = "qr-expired"
				case "err-client-outdated":
					reason = "client-outdated"
				case "err-scanned-without-multidevice":
					reason = "multidevice-required"
				}
				w.mu.Lock()
				current := w.qrAttempt == attempt && channelCtx.Err() == nil
				// Do not overwrite a more specific provider failure, or a
				// connection already authenticated by a simultaneous event.
				if current && w.state != "open" && w.connectionReason == "" {
					w.state = "close"
					w.qr = QR{}
					w.qrUntil = time.Time{}
					w.connectionReason = reason
					w.mu.Unlock()
					w.emit(Event{Name: "connection.update", Data: Object{"state": "close", "reason": reason}})
				} else {
					w.mu.Unlock()
				}
			}
		}
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		return QR{}, ctx.Err()
	case <-time.After(45 * time.Second):
		return QR{}, errors.New("QR not available")
	}
	if phone != "" {
		code, e := c.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
		if e != nil {
			return QR{}, e
		}
		w.mu.Lock()
		w.qr.PairingCode = code
		w.mu.Unlock()
		return QR{PairingCode: code}, nil
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.qr, nil
}
func (w *WA) Restart(ctx context.Context) error {
	w.op.Lock()
	defer w.op.Unlock()
	if w.closed || !w.registered() {
		return ErrDisconnected
	}
	if w.voipCalls != nil {
		w.voipCalls.reset()
	}
	w.client.Disconnect()
	w.cancelConnection()
	if e := w.applyProxy(); e != nil {
		return e
	}
	w.setState("connecting")
	return w.startConnection(ctx, w.client)
}
func (w *WA) Logout(ctx context.Context) error {
	w.op.Lock()
	defer w.op.Unlock()
	if w.closed {
		return ErrDisconnected
	}
	if w.client.Store.ID == nil {
		return ErrDisconnected
	}
	if e := w.client.Logout(ctx); e != nil {
		return e
	}
	if w.pgSession != nil {
		if e := w.pgSession.clearAfterLogout(w.db); e != nil {
			return e
		}
	}
	w.client.Disconnect()
	w.cancelConnection()
	if w.qrCancel != nil {
		w.qrCancel()
	}
	return w.newClient()
}
func (w *WA) Close() error {
	w.op.Lock()
	defer w.op.Unlock()
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	tracker := w.voipCalls
	w.mu.Unlock()
	if tracker != nil {
		tracker.retire()
	}
	if w.callEvents != nil {
		w.callEvents.close()
	}
	w.cancel()
	w.cancelConnection()
	if w.qrCancel != nil {
		w.qrCancel()
	}
	w.client.Disconnect()
	return w.db.Close()
}
func (w *WA) clientOpen() (*whatsmeow.Client, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed || w.state != "open" || w.client == nil || !w.client.IsLoggedIn() || !w.client.IsConnected() {
		return nil, ErrDisconnected
	}
	return w.client, nil
}

var phonePattern = regexp.MustCompile(`^\+?[0-9]{8,15}$`)

func jid(s string) (types.JID, error) {
	s = strings.TrimSpace(s)
	if phonePattern.MatchString(s) {
		return types.NewJID(strings.TrimPrefix(s, "+"), types.DefaultUserServer), nil
	}
	if strings.Contains(s, "@") {
		j, e := types.ParseJID(s)
		if e == nil && (j.Server == types.DefaultUserServer || j.Server == types.GroupServer || j.Server == types.HiddenUserServer || j.Server == types.BroadcastServer) {
			return j, nil
		}
	}
	return types.EmptyJID, bad("invalid recipient phone or JID")
}
func str(m Object, k string) string { v, _ := m[k].(string); return v }
func boolv(m Object, k string) bool { v, _ := m[k].(bool); return v }
func intv(m Object, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}
func list(m Object, k string) []string {
	switch v := m[k].(type) {
	case []string:
		return v
	case []any:
		o := []string{}
		for _, x := range v {
			if y, ok := x.(string); ok {
				o = append(o, y)
			}
		}
		return o
	}
	return nil
}
func groupJID(s string) (types.JID, error) {
	j, e := jid(s)
	if e != nil {
		return j, e
	}
	if j.Server != types.GroupServer {
		return j, bad("group JID required")
	}
	return j, nil
}
func messageObject(id, remote string, fromMe bool, participant string, ts time.Time, msg *waE2E.Message) (Message, error) {
	b, e := protojson.Marshal(msg)
	if e != nil {
		return Message{}, e
	}
	keys := Object{}
	_ = json.Unmarshal(b, &keys)
	typ := "unknown"
	for k := range keys {
		if k != "messageContextInfo" {
			typ = k
			break
		}
	}
	key := Object{"id": id, "remoteJid": remote, "fromMe": fromMe}
	if participant != "" && participant != remote {
		key["participant"] = participant
	}
	return Message{Key: key, Message: b, Timestamp: ts.Unix(), MessageType: typ}, nil
}
func contextInfo(r Request) (*waE2E.ContextInfo, error) {
	if r.MentionsEveryOne {
		return nil, ErrUnsupported
	}
	if len(r.Mentioned) == 0 && len(r.Quoted) == 0 {
		return nil, nil
	}
	c := &waE2E.ContextInfo{}
	for _, n := range r.Mentioned {
		j, e := jid(n)
		if e != nil {
			return nil, e
		}
		c.MentionedJID = append(c.MentionedJID, j.String())
	}
	if len(r.Quoted) > 0 && string(r.Quoted) != "null" {
		var q struct {
			Key     Object          `json:"key"`
			Message json.RawMessage `json:"message"`
		}
		if e := json.Unmarshal(r.Quoted, &q); e != nil || str(q.Key, "id") == "" {
			return nil, bad("invalid quoted message")
		}
		c.StanzaID = proto.String(str(q.Key, "id"))
		if remote := str(q.Key, "remoteJid"); remote != "" {
			c.RemoteJID = proto.String(remote)
		}
		if part := str(q.Key, "participant"); part != "" {
			c.Participant = proto.String(part)
		}
		if len(q.Message) > 0 {
			c.QuotedMessage = &waE2E.Message{}
			if e := protojson.Unmarshal(q.Message, c.QuotedMessage); e != nil {
				return nil, bad("invalid quoted protobuf message")
			}
		}
	}
	return c, nil
}
func (w *WA) Send(ctx context.Context, op string, r Request) (Message, error) {
	w.op.Lock()
	defer w.op.Unlock()
	c, e := w.clientOpen()
	if e != nil {
		return Message{}, e
	}
	target := r.Number
	if op == "sendStatus" {
		target = types.StatusBroadcastJID.String()
	}
	if op == "sendReaction" {
		target = str(r.Key, "remoteJid")
	}
	j, e := jid(target)
	if e != nil {
		return Message{}, e
	}
	if op != "sendReaction" && op != "sendStatus" {
		j, e = resolveSendRecipient(ctx, j, c.Store.LIDs.GetLIDForPN, c.IsOnWhatsApp, c.GetUserInfo)
		if e != nil {
			return Message{}, e
		}
	}
	if r.Presence != "" && op != "sendStatus" {
		switch r.Presence {
		case "composing":
			e = c.SendChatPresence(ctx, j, types.ChatPresenceComposing, types.ChatPresenceMediaText)
		case "recording":
			e = c.SendChatPresence(ctx, j, types.ChatPresenceComposing, types.ChatPresenceMediaAudio)
		case "paused":
			e = c.SendChatPresence(ctx, j, types.ChatPresencePaused, types.ChatPresenceMediaText)
		default:
			return Message{}, bad("invalid presence")
		}
		if e != nil {
			return Message{}, e
		}
		if r.Presence != "paused" {
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = c.SendChatPresence(ctx, j, types.ChatPresencePaused, types.ChatPresenceMediaText)
			}()
		}
	}
	if e = waitDelay(ctx, r.Delay); e != nil {
		return Message{}, e
	}
	if r.MentionsEveryOne {
		if j.Server != types.GroupServer {
			return Message{}, bad("mentionsEveryOne requires group")
		}
		g, e := c.GetGroupInfo(ctx, j)
		if e != nil {
			return Message{}, e
		}
		if len(g.Participants) > 1024 {
			return Message{}, bad("too many group participants")
		}
		for _, p := range g.Participants {
			r.Mentioned = append(r.Mentioned, p.JID.String())
		}
		r.MentionsEveryOne = false
	}
	ci, e := contextInfo(r)
	if e != nil {
		return Message{}, e
	}
	var msg *waE2E.Message
	switch op {
	case "sendButtons":
		msg, e = buildInteractive(ctx, c, r, ci)
		if e != nil {
			return Message{}, e
		}
	case "sendList":
		msg, e = buildList(r, ci)
		if e != nil {
			return Message{}, e
		}
	case "sendStatus":
		msg, e = buildStatus(ctx, c, r)
		if e != nil {
			return Message{}, e
		}
	case "sendText":
		if strings.TrimSpace(r.Text) == "" {
			return Message{}, bad("text is required")
		}
		msg = buildPreviewText(ctx, r, ci, linkPreviewClient)
	case "sendMedia", "sendWhatsAppAudio", "sendSticker", "sendPtv":
		msg, e = buildMedia(ctx, c, op, r, ci)
		if e != nil {
			return Message{}, e
		}
	case "sendLocation":
		if r.Latitude < -90 || r.Latitude > 90 || r.Longitude < -180 || r.Longitude > 180 {
			return Message{}, bad("invalid latitude or longitude")
		}
		msg = &waE2E.Message{LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(r.Latitude), DegreesLongitude: proto.Float64(r.Longitude), Name: proto.String(r.Name), Address: proto.String(r.Address), ContextInfo: ci}}
	case "sendReaction":
		id := str(r.Key, "id")
		if id == "" {
			return Message{}, bad("message id required")
		}
		sender := j
		if boolv(r.Key, "fromMe") {
			if c.Store.ID == nil {
				return Message{}, ErrDisconnected
			}
			sender = *c.Store.ID
		} else if p := str(r.Key, "participant"); p != "" {
			sender, e = jid(p)
			if e != nil {
				return Message{}, e
			}
		}
		msg = c.BuildReaction(j, sender, id, r.Reaction)
	case "sendPoll":
		if r.Name == "" || len(r.Values) < 2 || len(r.Values) > 12 || r.SelectableCount < 1 || r.SelectableCount > len(r.Values) {
			return Message{}, bad("invalid poll")
		}
		msg = c.BuildPollCreation(r.Name, r.Values, r.SelectableCount)
	case "sendContact":
		if len(r.Contact) == 0 || len(r.Contact) > 20 {
			return Message{}, bad("contact list required")
		}
		contacts := []*waE2E.ContactMessage{}
		for _, v := range r.Contact {
			name := strings.ReplaceAll(strings.ReplaceAll(str(v, "fullName"), "\r", ""), "\n", "")
			number := str(v, "phoneNumber")
			if number == "" {
				number = str(v, "wuid")
			}
			if !phonePattern.MatchString(number) || name == "" {
				return Message{}, bad("invalid contact")
			}
			escape := strings.NewReplacer("\\", "\\\\", ";", "\\;", ",", "\\,", "\r\n", "\\n", "\r", "\\n", "\n", "\\n")
			escaped := escape.Replace(name)
			vc := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:" + escaped + "\r\nTEL;TYPE=CELL;waid=" + strings.TrimPrefix(number, "+") + ":" + number + "\r\n"
			for _, f := range [][2]string{{"organization", "ORG"}, {"email", "EMAIL"}, {"url", "URL"}} {
				if value := str(v, f[0]); value != "" {
					vc += f[1] + ":" + escape.Replace(value) + "\r\n"
				}
			}
			vc += "END:VCARD"
			contacts = append(contacts, &waE2E.ContactMessage{DisplayName: proto.String(name), Vcard: proto.String(vc)})
		}
		if len(contacts) == 1 {
			contacts[0].ContextInfo = ci
			msg = &waE2E.Message{ContactMessage: contacts[0]}
		} else {
			msg = &waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{DisplayName: proto.String("Contacts"), Contacts: contacts, ContextInfo: ci}}
		}
	default:
		return Message{}, ErrUnsupported
	}
	res, e := c.SendMessage(ctx, j, msg)
	if e != nil {
		return Message{}, classifySendFailure(e)
	}
	m, e := messageObject(res.ID, j.String(), true, res.Sender.String(), res.Timestamp, msg)
	m.Status = "PENDING"
	return m, e
}
func buildMedia(ctx context.Context, c *whatsmeow.Client, op string, r Request, ci *waE2E.ContextInfo) (*waE2E.Message, error) {
	typ := r.MediaType
	if op == "sendWhatsAppAudio" {
		typ = "audio"
	} else if op == "sendSticker" {
		typ = "sticker"
	} else if op == "sendPtv" {
		typ = "ptv"
	}
	if len(r.Bytes) == 0 || len(r.Bytes) > maxMedia {
		return nil, bad("invalid media size")
	}
	mime := r.MIME
	if mime == "" {
		return nil, bad("mimetype is required")
	}
	mt := whatsmeow.MediaDocument
	switch typ {
	case "image", "sticker":
		mt = whatsmeow.MediaImage
	case "video", "ptv":
		mt = whatsmeow.MediaVideo
	case "audio":
		mt = whatsmeow.MediaAudio
	case "document":
		if r.Filename == "" {
			return nil, bad("fileName is required")
		}
	default:
		return nil, bad("unsupported mediatype")
	}
	ptt := false
	if op == "sendWhatsAppAudio" {
		switch r.Intent {
		case "", "voice_note", "dictation", "transcription":
			ptt = true
		case "auto":
			ptt = r.Recorded
		case "attachment", "music", "generic_audio":
			ptt = false
		default:
			return nil, bad("invalid audio intent")
		}
		if r.PTT != nil {
			if r.Intent != "" && r.Intent != "auto" && *r.PTT != ptt {
				return nil, bad("ptt conflicts with intent")
			}
			ptt = *r.PTT
		}
		if ptt && (!strings.HasPrefix(strings.ToLower(mime), "audio/ogg") || !strings.Contains(string(r.Bytes[:min(len(r.Bytes), 65536)]), "OpusHead")) {
			return nil, bad("voice notes must already be OGG/Opus; conversion is not included")
		}
	}
	if typ == "sticker" && mime != "image/webp" {
		return nil, bad("stickers must already be WebP")
	}
	up, e := c.Upload(ctx, r.Bytes, mt)
	if e != nil {
		return nil, e
	}
	switch typ {
	case "image":
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, FileLength: &up.FileLength, Mimetype: &mime, Caption: &r.Caption, ContextInfo: ci}}, nil
	case "video", "ptv":
		v := &waE2E.VideoMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, FileLength: &up.FileLength, Mimetype: &mime, Caption: &r.Caption, ContextInfo: ci}
		if typ == "ptv" {
			return &waE2E.Message{PtvMessage: v}, nil
		}
		return &waE2E.Message{VideoMessage: v}, nil
	case "audio":
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, FileLength: &up.FileLength, Mimetype: &mime, PTT: &ptt, ContextInfo: ci}}, nil
	case "document":
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, FileLength: &up.FileLength, Mimetype: &mime, FileName: &r.Filename, Caption: &r.Caption, ContextInfo: ci}}, nil
	case "sticker":
		return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileSHA256: up.FileSHA256, FileEncSHA256: up.FileEncSHA256, FileLength: &up.FileLength, Mimetype: &mime, ContextInfo: ci}}, nil
	}
	return nil, ErrUnsupported
}
func (w *WA) Download(ctx context.Context, m Message) ([]byte, string, error) {
	w.op.Lock()
	defer w.op.Unlock()
	c, e := w.clientOpen()
	if e != nil {
		return nil, "", e
	}
	p := &waE2E.Message{}
	if e = protojson.Unmarshal(m.Message, p); e != nil {
		return nil, "", bad("message media format invalid")
	}
	var size uint64
	switch {
	case p.ImageMessage != nil:
		size = p.ImageMessage.GetFileLength()
	case p.VideoMessage != nil:
		size = p.VideoMessage.GetFileLength()
	case p.AudioMessage != nil:
		size = p.AudioMessage.GetFileLength()
	case p.DocumentMessage != nil:
		size = p.DocumentMessage.GetFileLength()
	case p.StickerMessage != nil:
		size = p.StickerMessage.GetFileLength()
	case p.PtvMessage != nil:
		size = p.PtvMessage.GetFileLength()
	}
	if size == 0 || size > maxMedia {
		return nil, "", bad("media file length unavailable or exceeds limit")
	}
	b, e := c.DownloadAny(ctx, p)
	if e != nil {
		return nil, "", e
	}
	if len(b) > maxMedia {
		return nil, "", bad("media exceeds limit")
	}
	mime := "application/octet-stream"
	switch {
	case p.ImageMessage != nil:
		mime = p.ImageMessage.GetMimetype()
	case p.VideoMessage != nil:
		mime = p.VideoMessage.GetMimetype()
	case p.AudioMessage != nil:
		mime = p.AudioMessage.GetMimetype()
	case p.DocumentMessage != nil:
		mime = p.DocumentMessage.GetMimetype()
	case p.StickerMessage != nil:
		mime = p.StickerMessage.GetMimetype()
	}
	return b, mime, nil
}
func (w *WA) Call(ctx context.Context, op string, b Object) (any, error) {
	w.op.Lock()
	defer w.op.Unlock()
	if op == "capabilities" {
		return Object{"audio": false, "video": false, "engine": "whatsmeow-signaling-only", "rejectIncoming": true, "reason": nativeVoIPReason(), "connected": w.State() == "open"}, nil
	}
	if op == "list" {
		w.mu.RLock()
		out := []Object{}
		for _, v := range w.calls {
			out = append(out, Object{"callId": v.CallID, "from": v.From.String(), "status": "offer", "timestamp": v.Timestamp.Unix()})
		}
		w.mu.RUnlock()
		return out, nil
	}
	if op == "baileysGetAuthState" {
		w.mu.RLock()
		defer w.mu.RUnlock()
		if w.closed || w.client == nil {
			return nil, ErrDisconnected
		}
		return nativeAuthState(w.client.Store)
	}
	c, e := w.clientOpen()
	if e != nil {
		return nil, e
	}
	switch op {
	case "baileysGenerateMessageTag":
		return c.DangerousInternals().GenerateRequestID(), nil
	case "baileysAssertSessions":
		return assertNativeSessions(ctx, c, b)
	case "baileysOnWhatsapp":
		raw := str(b, "jid")
		j, e := jid(raw)
		if e != nil || j.Server != types.DefaultUserServer {
			return nil, bad("Individual phone JID required")
		}
		res, e := c.IsOnWhatsApp(ctx, []string{"+" + j.User})
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, v := range res {
			out = append(out, Object{"jid": v.JID.String(), "exists": v.IsIn})
		}
		return out, nil
	case "baileysProfilePictureUrl":
		j, e := jid(str(b, "jid"))
		if e != nil {
			return nil, e
		}
		kind := str(b, "type")
		if kind != "" && kind != "image" && kind != "preview" {
			return nil, bad("Invalid profile picture type")
		}
		ms := intv(b, "timeoutMs")
		if ms > 0 && ms < 90000 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
			defer cancel()
		}
		pic, e := c.GetProfilePictureInfo(ctx, j, &whatsmeow.GetProfilePictureParams{Preview: kind == "preview"})
		if e != nil {
			return nil, e
		}
		if pic == nil {
			return nil, nil
		}
		return pic.URL, nil
	case "baileysGetUSyncDevices":
		ids := list(b, "jids")
		if len(ids) == 0 || len(ids) > 100 {
			return nil, bad("jids must contain 1–100 recipients")
		}
		if cache, ok := b["useCache"].(bool); ok && !cache {
			return nil, ErrUnsupported
		}
		jids := []types.JID{}
		for _, raw := range ids {
			j, e := jid(raw)
			if e != nil || j.Server != types.DefaultUserServer {
				return nil, bad("Individual phone JID required")
			}
			jids = append(jids, j)
		}
		devices, e := c.GetUserDevices(ctx, jids)
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, v := range devices {
			if boolv(b, "ignoreZeroDevices") && v.Device == 0 {
				continue
			}
			out = append(out, Object{"user": v.User, "device": v.Device, "server": v.Server, "jid": v.String()})
		}
		return out, nil
	case "whatsappNumbers":
		nums := list(b, "numbers")
		if len(nums) == 0 || len(nums) > 100 {
			return nil, bad("numbers must contain 1–100 recipients")
		}
		r, e := c.IsOnWhatsApp(ctx, nums)
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, n := range r {
			out = append(out, Object{"jid": n.JID.String(), "exists": n.IsIn, "number": n.Query})
		}
		return out, nil
	case "fetchProfilePictureUrl":
		j, e := jid(str(b, "number"))
		if e != nil {
			return nil, e
		}
		v, e := c.GetProfilePictureInfo(ctx, j, nil)
		if e != nil {
			return nil, e
		}
		if v == nil {
			return Object{"wuid": j.String(), "profilePictureUrl": nil}, nil
		}
		return Object{"wuid": j.String(), "profilePictureUrl": v.URL}, nil
	case "fetchProfile":
		j, e := jid(str(b, "number"))
		if e != nil {
			return nil, e
		}
		v, e := c.GetUserInfo(ctx, []types.JID{j})
		if e != nil {
			return nil, e
		}
		name := ""
		if info, err := c.Store.Contacts.GetContact(ctx, j); err == nil {
			name = info.FullName
			if name == "" {
				name = info.PushName
			}
		}
		return Object{"wuid": j.String(), "name": name, "status": v[j].Status, "pictureId": v[j].PictureID}, nil
	case "findContacts":
		query, e := parseContactQuery(b)
		if e != nil {
			return nil, e
		}
		all, e := c.Store.Contacts.GetAllContacts(ctx)
		if e != nil {
			return nil, e
		}
		return nativeContactRows(w.instanceID, all, query), nil
	case "fetchPrivacySettings":
		v := c.GetPrivacySettings(ctx)
		return Object{"readreceipts": v.ReadReceipts, "profile": v.Profile, "status": v.Status, "online": v.Online, "last": v.LastSeen, "groupadd": v.GroupAdd}, nil
	case "updateBlockStatus":
		j, e := jid(str(b, "number"))
		if e != nil {
			return nil, e
		}
		v := str(b, "status")
		if v != "block" && v != "unblock" {
			return nil, bad("invalid block status")
		}
		_, e = c.UpdateBlocklist(ctx, j, events.BlocklistChangeAction(v), "")
		return Object{"status": v, "number": j.String()}, e
	case "updateMessage":
		j, e := jid(str(b, "number"))
		if e != nil {
			return nil, e
		}
		k, _ := b["key"].(map[string]any)
		id := str(k, "id")
		text := str(b, "text")
		if id == "" || text == "" || !boolv(k, "fromMe") {
			return nil, bad("own message id and text required")
		}
		msg := c.BuildEdit(j, id, &waE2E.Message{Conversation: proto.String(text)})
		v, e := c.SendMessage(ctx, j, msg)
		if e != nil {
			return nil, e
		}
		return messageObject(v.ID, j.String(), true, v.Sender.String(), v.Timestamp, msg)
	case "inviteInfo":
		g, e := c.GetGroupInfoFromLink(ctx, str(b, "inviteCode"))
		if e != nil {
			return nil, e
		}
		return groupObject(g), nil
	case "updateGroupDescription":
		j, e := groupJID(str(b, "groupJid"))
		if e != nil {
			return nil, e
		}
		g, e := c.GetGroupInfo(ctx, j)
		if e != nil {
			return nil, e
		}
		_ = g
		e = c.SetGroupDescription(ctx, j, str(b, "description"))
		return Object{"groupJid": j.String(), "status": "SUCCESS"}, e
	case "setPresence":
		v := str(b, "presence")
		switch v {
		case "available":
			e = c.SendPresence(ctx, types.PresenceAvailable)
		case "unavailable":
			e = c.SendPresence(ctx, types.PresenceUnavailable)
		default:
			return nil, bad("invalid presence")
		}
		return Object{"presence": v}, e
	case "sendPresence":
		j, e := jid(str(b, "number"))
		if e != nil {
			return nil, e
		}
		v := str(b, "presence")
		switch v {
		case "composing":
			e = c.SendChatPresence(ctx, j, types.ChatPresenceComposing, types.ChatPresenceMediaText)
		case "recording":
			e = c.SendChatPresence(ctx, j, types.ChatPresenceComposing, types.ChatPresenceMediaAudio)
		case "paused":
			e = c.SendChatPresence(ctx, j, types.ChatPresencePaused, types.ChatPresenceMediaText)
		default:
			return nil, bad("invalid presence")
		}
		return Object{"presence": v}, e
	case "markMessageAsRead", "markMessageAsPlayed":
		k := "readMessages"
		if op == "markMessageAsPlayed" {
			k = "playedMessages"
		}
		items, _ := b[k].([]any)
		if len(items) == 0 || len(items) > 100 {
			return nil, bad("invalid message list")
		}
		for _, raw := range items {
			x, ok := raw.(map[string]any)
			if !ok {
				return nil, bad("invalid message key")
			}
			j, e := jid(str(x, "remoteJid"))
			if e != nil {
				return nil, e
			}
			sender := j
			if p := str(x, "participant"); p != "" {
				sender, e = jid(p)
				if e != nil {
					return nil, e
				}
			}
			id := str(x, "id")
			if id == "" {
				return nil, bad("message id required")
			}
			if op == "markMessageAsPlayed" {
				e = c.MarkRead(ctx, []types.MessageID{id}, time.Now(), j, sender, types.ReceiptTypePlayed)
			} else {
				e = c.MarkRead(ctx, []types.MessageID{id}, time.Now(), j, sender)
			}
			if e != nil {
				return nil, e
			}
		}
		return Object{"message": "success"}, nil
	case "deleteMessageForEveryone":
		j, e := jid(str(b, "remoteJid"))
		if e != nil {
			return nil, e
		}
		sender := j
		if boolv(b, "fromMe") {
			sender = *c.Store.ID
		} else if p := str(b, "participant"); p != "" {
			sender, e = jid(p)
			if e != nil {
				return nil, e
			}
		}
		if str(b, "id") == "" {
			return nil, bad("message id required")
		}
		v, e := c.SendMessage(ctx, j, c.BuildRevoke(j, sender, str(b, "id")))
		return Object{"key": Object{"id": v.ID, "remoteJid": j.String()}}, e
	case "fetchAllGroups":
		gs, e := c.GetJoinedGroups(ctx)
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, g := range gs {
			out = append(out, groupObject(g))
		}
		return out, nil
	case "findGroupInfos", "participants":
		j, e := groupJID(str(b, "groupJid"))
		if e != nil {
			return nil, e
		}
		g, e := c.GetGroupInfo(ctx, j)
		if e != nil {
			return nil, e
		}
		o := groupObject(g)
		if op == "participants" {
			return Object{"participants": o["participants"]}, nil
		}
		return o, nil
	case "create":
		name := str(b, "subject")
		if name == "" {
			return nil, bad("subject required")
		}
		ps := []types.JID{}
		for _, n := range list(b, "participants") {
			j, e := jid(n)
			if e != nil {
				return nil, e
			}
			ps = append(ps, j)
		}
		g, e := c.CreateGroup(ctx, whatsmeow.ReqCreateGroup{Name: name, Participants: ps})
		if e != nil {
			return nil, e
		}
		return groupObject(g), nil
	case "updateGroupSubject", "leaveGroup", "inviteCode", "revokeInviteCode", "updateSetting", "updateParticipant", "toggleEphemeral":
		j, e := groupJID(str(b, "groupJid"))
		if e != nil {
			return nil, e
		}
		switch op {
		case "updateGroupSubject":
			e = c.SetGroupName(ctx, j, str(b, "subject"))
		case "leaveGroup":
			e = c.LeaveGroup(ctx, j)
		case "inviteCode", "revokeInviteCode":
			v, e := c.GetGroupInviteLink(ctx, j, op == "revokeInviteCode")
			return Object{"inviteUrl": v, "inviteCode": strings.TrimPrefix(v, "https://chat.whatsapp.com/")}, e
		case "updateSetting":
			switch str(b, "action") {
			case "announcement":
				e = c.SetGroupAnnounce(ctx, j, true)
			case "not_announcement":
				e = c.SetGroupAnnounce(ctx, j, false)
			case "locked":
				e = c.SetGroupLocked(ctx, j, true)
			case "unlocked":
				e = c.SetGroupLocked(ctx, j, false)
			default:
				return nil, bad("invalid action")
			}
		case "updateParticipant":
			ps := []types.JID{}
			for _, n := range list(b, "participants") {
				p, e := jid(n)
				if e != nil {
					return nil, e
				}
				ps = append(ps, p)
			}
			action := str(b, "action")
			switch action {
			case "add", "remove", "promote", "demote":
			default:
				return nil, bad("invalid action")
			}
			v, e := c.UpdateGroupParticipants(ctx, j, ps, whatsmeow.ParticipantChange(action))
			return v, e
		case "toggleEphemeral":
			n := intv(b, "expiration")
			switch n {
			case 0, 86400, 604800, 7776000:
			default:
				return nil, bad("invalid expiration")
			}
			e = c.SetDisappearingTimer(ctx, j, time.Duration(n)*time.Second, time.Now())
		}
		return Object{"groupJid": j.String(), "status": "SUCCESS"}, e
	case "acceptInviteCode":
		v, e := c.JoinGroupWithLink(ctx, str(b, "inviteCode"))
		return Object{"groupJid": v.String()}, e
	default:
		return w.callExtra(ctx, c, op, b)
	}
}
func groupObject(g *types.GroupInfo) Object {
	p := []Object{}
	for _, v := range g.Participants {
		role := "member"
		if v.IsSuperAdmin {
			role = "superadmin"
		} else if v.IsAdmin {
			role = "admin"
		}
		p = append(p, Object{"id": v.JID.String(), "admin": role})
	}
	return Object{"id": g.JID.String(), "subject": g.Name, "desc": g.Topic, "size": len(p), "participants": p}
}

var _ = fmt.Sprintf

func (w *WA) Configure(settings Object) {
	w.mu.Lock()
	w.settings = Object{}
	for k, v := range settings {
		w.settings[k] = v
	}
	if w.nativeVoIP && w.voipCalls != nil {
		w.voipCalls.mu.Lock()
		w.voipCalls.limit = effectiveNativeLimit(nativeVoIPLimit(), w.settings)
		w.voipCalls.mu.Unlock()
	}
	w.mu.Unlock()
}
func (w *WA) setting(k string) bool { w.mu.RLock(); defer w.mu.RUnlock(); return boolv(w.settings, k) }
func (w *WA) settingText(k string) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return str(w.settings, k)
}
