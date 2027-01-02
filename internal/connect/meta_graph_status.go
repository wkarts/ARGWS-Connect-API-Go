package connect

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func graphStatusProvider(i Instance) error {
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		return ErrUnsupported
	}
	return nil
}
func graphBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	if s, ok := v.(string); ok {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true", "1", "yes", "on":
			return true
		}
	}
	return false
}
func graphStatusRequest(w http.ResponseWriter, r *http.Request) (Request, error) {
	var q Request
	var v Object
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if typ == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		if e := r.ParseMultipartForm(1 << 20); e != nil {
			return q, bad("invalid multipart status")
		}
		defer r.MultipartForm.RemoveAll()
		v = Object{}
		for _, k := range []string{"messaging_product", "type", "content", "caption", "background_color", "font", "all_contacts", "status_jid_list", "text", "image", "video", "audio"} {
			if a := r.FormValue(k); a != "" {
				if k == "text" || k == "image" || k == "video" || k == "audio" {
					var o Object
					if json.Unmarshal([]byte(a), &o) != nil {
						return q, bad("invalid nested status")
					}
					v[k] = o
				} else {
					v[k] = a
				}
			}
		}
		f, h, e := r.FormFile("file")
		if e == nil {
			defer f.Close()
			q.Bytes, e = io.ReadAll(io.LimitReader(f, maxMedia+1))
			if e != nil || len(q.Bytes) == 0 || len(q.Bytes) > maxMedia {
				return q, bad("invalid status media file")
			}
			q.MIME = strings.Split(h.Header.Get("Content-Type"), ";")[0]
			q.Filename = h.Filename
		} else if e != http.ErrMissingFile {
			return q, bad("invalid status file")
		}
	} else {
		if e := decode(w, r, &v); e != nil {
			return q, e
		}
	}
	if product, ok := v["messaging_product"]; ok && product != "whatsapp" {
		return q, bad("messaging_product must be whatsapp")
	}
	q.StatusType = strings.ToLower(strings.TrimSpace(str(v, "type")))
	switch q.StatusType {
	case "text", "image", "video", "audio":
	default:
		return q, bad("type must be text, image, video or audio")
	}
	q.AllContacts = graphBool(v["all_contacts"])
	if value, exists := v["status_jid_list"]; exists && value != nil {
		// Never broaden a targeted or malformed audience to all contacts.
		switch a := value.(type) {
		case []any:
			if len(a) > 0 {
				return q, ErrUnsupported
			}
		case string:
			if strings.TrimSpace(a) != "" && strings.TrimSpace(a) != "[]" {
				return q, ErrUnsupported
			}
		default:
			return q, bad("invalid status_jid_list")
		}
	}
	if !q.AllContacts {
		return q, bad("Explicit all_contacts=true required for available status provider")
	}
	nested := asObject(v[q.StatusType])
	q.Content = str(v, "content")
	q.Caption = str(v, "caption")
	if q.Caption == "" {
		q.Caption = str(nested, "caption")
	}
	if q.StatusType == "text" {
		if len(q.Bytes) > 0 {
			return q, bad("text status cannot include a file")
		}
		if s := str(nested, "body"); s != "" {
			q.Content = s
		}
		if strings.TrimSpace(q.Content) == "" {
			return q, bad("Status content is required")
		}
	} else {
		q.MediaType = q.StatusType
		if len(q.Bytes) == 0 {
			q.Media = str(nested, "link")
			if q.Media == "" {
				q.GraphMediaID = str(nested, "id")
			}
			if q.Media == "" && q.GraphMediaID == "" {
				return q, bad("Status media link, ID or file required")
			}
		}
		q.Content = q.Media
		if len(q.Bytes) > 0 && q.Content == "" {
			q.Content = "uploaded"
		}
	}
	q.BackgroundColor = str(v, "background_color")
	if q.BackgroundColor == "" {
		q.BackgroundColor = str(nested, "background_color")
	}
	if q.BackgroundColor == "" {
		q.BackgroundColor = "#FFFFFF"
	}
	f := v["font"]
	if f == nil {
		f = nested["font"]
	}
	font := int32(1)
	switch x := f.(type) {
	case float64:
		if x >= 0 && x <= 5 && x == float64(int32(x)) {
			font = int32(x)
		}
	case string:
		if n, e := strconv.ParseInt(x, 10, 32); e == nil && n >= 0 && n <= 5 {
			font = int32(n)
		}
	}
	q.Font = &font
	if q.StatusType == "text" {
		if _, e := buildStatus(context.Background(), nil, q); e != nil {
			return q, e
		}
	}
	return q, nil
}
func (s *Server) graphPublishStatus(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorize(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = graphStatusProvider(i); e != nil {
		writeError(w, e)
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	if engine.State() != "open" {
		writeError(w, ErrDisconnected)
		return
	}
	q, e := graphStatusRequest(w, r)
	if e != nil {
		writeError(w, e)
		return
	}
	id, e := s.graphIdentity(i)
	if e != nil {
		writeError(w, e)
		return
	}
	q.Number = id.Display
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if q.StatusType != "text" {
		if q.GraphMediaID != "" {
			if e = s.graphMediaFill(ctx, i, q.GraphMediaID, &q); e != nil {
				writeError(w, e)
				return
			}
		}
		if e = s.resolveMedia(ctx, &q, "sendMedia"); e != nil {
			writeError(w, e)
			return
		}
	}
	m, e := engine.Send(ctx, "sendStatus", q)
	if e != nil {
		writeError(w, e)
		return
	}
	if str(m.Key, "id") == "" || str(m.Key, "remoteJid") != "status@broadcast" || !boolv(m.Key, "fromMe") {
		writeError(w, &ResponseError{502, "Provider returned an unconfirmed status result; check before resending"})
		return
	}
	out := Object{"messaging_product": "whatsapp", "status": "published", "messages": []Object{{"id": str(m.Key, "id")}}, "connect_api": Object{"target": "status@broadcast"}}
	m.InstanceID = i.ID
	if e = s.store.SaveMessage(i.ID, m); e != nil {
		out["warning"] = "Provider accepted; local persistence failed; do not resend"
		write(w, 202, out)
		return
	}
	_ = s.store.SaveUpdate(i.ID, str(m.Key, "id"), "status@broadcast", "SERVER_ACK")
	s.mediaQueue(i, m) // only after successful message persistence
	s.enqueue(i, Event{Name: "send.message", Data: m})
	write(w, 200, out)
}
func graphStatusSummary(m Message) Object {
	var body Object
	_ = json.Unmarshal(m.Message, &body)
	text := str(body, "conversation")
	if text == "" {
		text = str(asObject(body["extendedTextMessage"]), "text")
	}
	if text == "" {
		for _, key := range []string{"imageMessage", "videoMessage", "audioMessage"} {
			if v := str(asObject(body[key]), "caption"); v != "" {
				text = v
				break
			}
		}
	}
	var value, timestamp any
	if text != "" {
		value = text
	}
	if m.Timestamp > 0 {
		timestamp = time.Unix(m.Timestamp, 0).UTC().Format(time.RFC3339)
	}
	return Object{"id": str(m.Key, "id"), "type": m.MessageType, "text": value, "timestamp": timestamp, "from_me": boolv(m.Key, "fromMe"), "remote_jid": "status@broadcast"}
}
func (s *Server) graphListStatuses(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorize(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = graphStatusProvider(i); e != nil {
		writeError(w, e)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		page = 10000
	}
	records, n, e := s.store.PublishedStatuses(i.ID, limit, (page-1)*limit)
	if e != nil {
		writeError(w, e)
		return
	}
	data := []Object{}
	for _, m := range records {
		data = append(data, graphStatusSummary(m))
	}
	write(w, 200, Object{"messaging_product": "whatsapp", "data": data, "paging": Object{"total": n, "page": page, "limit": limit, "pages": (n + limit - 1) / limit}, "connect_api": Object{"target": "status@broadcast"}})
}
func (s *Server) graphStatusItem(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorize(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = graphStatusProvider(i); e != nil {
		writeError(w, e)
		return
	}
	id := r.PathValue("statusId")
	if !statusPattern.MatchString(id) {
		writeError(w, bad("Invalid status identifier"))
		return
	}
	m, e := s.store.Message(i.ID, id, "status@broadcast")
	if e != nil || !boolv(m.Key, "fromMe") || strings.EqualFold(m.Status, "DELETED") {
		writeError(w, &ResponseError{404, "Published status was not found"})
		return
	}
	out := Object{"messaging_product": "whatsapp", "id": id, "connect_api": Object{"target": "status@broadcast"}}
	if r.Method == "GET" {
		views, e := s.store.StatusViews(i.ID, id)
		if e != nil {
			writeError(w, e)
			return
		}
		out["count"] = len(views)
		out["data"] = views
		write(w, 200, out)
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	if engine.State() != "open" {
		writeError(w, ErrDisconnected)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if _, e = engine.Call(ctx, "deleteMessageForEveryone", Object{"id": id, "remoteJid": "status@broadcast", "fromMe": true}); e != nil {
		writeError(w, e)
		return
	}
	out["deleted"] = true
	if e = s.store.DeleteStatus(i.ID, id); e != nil {
		out["warning"] = "Provider accepted deletion; local persistence failed"
		write(w, 202, out)
		return
	}
	write(w, 200, out)
}
