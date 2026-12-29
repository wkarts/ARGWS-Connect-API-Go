package connect

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type Object = map[string]any

var ErrUnsupported = errors.New("operation not supported by this provider")
var ErrDisconnected = errors.New("instance is not connected")

type QR struct {
	Code        string `json:"code,omitempty"`
	Base64      string `json:"base64,omitempty"`
	PairingCode string `json:"pairingCode,omitempty"`
	Count       int    `json:"count,omitempty"`
}
type Instance struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Integration string `json:"integration"`
	Number      string `json:"number"`
	Status      string `json:"connectionStatus"`
	OwnerJID    string `json:"ownerJid,omitempty"`
	ProfileName string `json:"profileName,omitempty"`
	TokenHash   string `json:"-"`
	Created     string `json:"createdAt"`
}
type Target struct {
	PhoneNumbers []string          `json:"phoneNumbers"`
	Name         string            `json:"name,omitempty"`
	Enabled      bool              `json:"enabled"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers,omitempty"`
	ByEvents     bool              `json:"byEvents"`
	Events       []string          `json:"events"`
}
type Webhook struct {
	PhoneNumbers []string          `json:"phoneNumbers"`
	Enabled      bool              `json:"enabled"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers,omitempty"`
	ByEvents     bool              `json:"webhookByEvents"`
	Base64       bool              `json:"webhookBase64"`
	Events       []string          `json:"events"`
	Additional   []Target          `json:"additionalTargets"`
}
type WebhookInput struct {
	PhoneNumbers []string          `json:"phoneNumbers"`
	Enabled      bool              `json:"enabled"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	ByEvents     bool              `json:"byEvents"`
	Base64       bool              `json:"base64"`
	Events       []string          `json:"events"`
	Additional   *[]Target         `json:"additionalTargets,omitempty"`
}
type Message struct {
	SourceID    string          `json:"id,omitempty"`
	SessionID   string          `json:"sessionId,omitempty"`
	Participant string          `json:"participant,omitempty"`
	Source      string          `json:"source,omitempty"`
	ContextInfo json.RawMessage `json:"contextInfo,omitempty"`
	Key         Object          `json:"key"`
	Message     json.RawMessage `json:"message"`
	Timestamp   int64           `json:"messageTimestamp"`
	Status      string          `json:"status,omitempty"`
	InstanceID  string          `json:"instanceId,omitempty"`
	MessageType string          `json:"messageType,omitempty"`
	PushName    string          `json:"pushName,omitempty"`
}
type Request struct {
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	Footer          string   `json:"footer"`
	FooterText      string   `json:"footerText"`
	ButtonText      string   `json:"buttonText"`
	Buttons         []Object `json:"buttons"`
	Sections        []Object `json:"sections"`
	ThumbnailURL    string   `json:"thumbnailUrl"`
	StatusType      string   `json:"type"`
	Content         string   `json:"content"`
	AllContacts     bool     `json:"allContacts"`
	StatusJIDs      []string `json:"statusJidList"`
	BackgroundColor string   `json:"backgroundColor"`
	Font            *int32   `json:"font"`
	Presence        string   `json:"presence"`

	Number           string                `json:"number"`
	Text             string                `json:"text"`
	Delay            int                   `json:"delay"`
	LinkPreview      *bool                 `json:"linkPreview,omitempty"`
	MentionsEveryOne bool                  `json:"mentionsEveryOne"`
	Mentioned        []string              `json:"mentioned"`
	Quoted           json.RawMessage       `json:"quoted,omitempty"`
	Media            string                `json:"media"`
	MediaType        string                `json:"mediatype"`
	MIME             string                `json:"mimetype"`
	Caption          string                `json:"caption"`
	Filename         string                `json:"fileName"`
	Audio            string                `json:"audio"`
	Video            string                `json:"video"`
	Sticker          string                `json:"sticker"`
	Intent           string                `json:"intent"`
	PTT              *bool                 `json:"ptt"`
	Recorded         bool                  `json:"recordedByMicrophone"`
	Encoding         *bool                 `json:"encoding"`
	Latitude         float64               `json:"latitude"`
	Longitude        float64               `json:"longitude"`
	Name             string                `json:"name"`
	Address          string                `json:"address"`
	Key              Object                `json:"key"`
	Reaction         string                `json:"reaction"`
	Values           []string              `json:"values"`
	SelectableCount  int                   `json:"selectableCount"`
	Contact          []Object              `json:"contact"`
	Bytes            []byte                `json:"-"`
	GraphMediaID     string                `json:"-"`
	TemplateLayout   *nativeTemplateLayout `json:"-"`
}
type Event struct {
	Name        string
	Data        any
	OwnerJID    string
	ProfileName string
	Message     *Message
}
type Engine interface {
	State() string
	Identity() (string, string)
	Connect(context.Context, string) (QR, error)
	Restart(context.Context) error
	Logout(context.Context) error
	Close() error
	Send(context.Context, string, Request) (Message, error)
	Call(context.Context, string, Object) (any, error)
	Download(context.Context, Message) ([]byte, string, error)
}
type Factory func(Instance, func(Event)) (Engine, error)
type ResponseError struct {
	Code    int
	Message string
}

func (e *ResponseError) Error() string { return e.Message }
func bad(s string) error               { return &ResponseError{400, s} }
func conflict(s string) error          { return &ResponseError{409, s} }
func waitDelay(ctx context.Context, ms int) error {
	if ms < 0 || ms > 30000 {
		return bad("delay must be between 0 and 30000ms")
	}
	if ms == 0 {
		return nil
	}
	t := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
