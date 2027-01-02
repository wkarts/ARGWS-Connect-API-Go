package connect

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type botRequester func(context.Context, string, string, map[string]string, Object) ([]byte, error)

func approvedBotEndpoint(raw string) bool {
	if validURL(raw) != nil {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && strings.EqualFold(os.Getenv("CHATBOT_ALLOW_HTTP"), "true")) {
		return false
	}
	for _, host := range strings.Split(os.Getenv("CHATBOT_ALLOWED_HOSTS"), ",") {
		if strings.EqualFold(strings.TrimSpace(host), u.Hostname()) && host != "" {
			return true
		}
	}
	return false
}
func (s *Server) botHTTPRequest(ctx context.Context, method, endpoint string, headers map[string]string, payload Object) ([]byte, error) {
	// OpenAI has a fixed official endpoint; all other destinations require exact operator allowlist.
	if endpoint != "https://api.openai.com/v1/chat/completions" && endpoint != "https://api.openai.com/v1/models" && !approvedBotEndpoint(endpoint) {
		return nil, bad("Chatbot endpoint is not approved")
	}
	var body io.Reader
	if payload != nil {
		raw, e := json.Marshal(payload)
		if e != nil {
			return nil, e
		}
		body = bytes.NewReader(raw)
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return nil, e
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *s.network.Client
	client.Timeout = 60 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("chatbot redirect blocked") }
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("CHATBOT_NETWORK")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("CHATBOT_PROVIDER_REJECTED")
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if e != nil || len(raw) > 2<<20 {
		return nil, errors.New("CHATBOT_RESPONSE_LIMIT")
	}
	return raw, nil
}

type botReply struct {
	Text, Session string
	History       []Object
	Raw           Object
}

func asObject(v any) Object   { m, _ := v.(map[string]any); return m }
func objectArray(v any) []any { a, _ := v.([]any); return a }
func botText(raw []byte) (Object, error) {
	var v Object
	if json.Unmarshal(raw, &v) != nil {
		return nil, errors.New("CHATBOT_RESPONSE_INVALID")
	}
	return v, nil
}
func botField(v Object, keys ...string) string {
	for _, k := range keys {
		if s := str(v, k); s != "" {
			return s
		}
	}
	return ""
}
func typebotRichText(x any) string {
	switch v := x.(type) {
	case string:
		return v
	case []any:
		parts := []string{}
		for _, item := range v {
			if t := typebotRichText(item); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "")
	case map[string]any:
		if t := str(v, "text"); t != "" {
			return t
		}
		if kids, ok := v["children"]; ok {
			return typebotRichText(kids)
		}
		if rich, ok := v["richText"]; ok {
			return typebotRichText(rich)
		}
	}
	return ""
}
func executeBot(ctx context.Context, request botRequester, provider string, cfg Object, session string, history []Object, i Instance, msg Message, text string, manualStart bool) (botReply, error) {
	var endpoint string
	headers := map[string]string{}
	payload := Object{}
	jid := str(msg.Key, "remoteJid")
	id := str(msg.Key, "id")
	meta := Object{"remoteJid": jid, "pushName": msg.PushName, "instanceName": i.Name, "fromMe": false}
	// Avoid forwarding a local API token to the provider by default. External callbacks must have a separate, scoped credential.
	if token := str(cfg, "callbackToken"); token != "" {
		meta["apiKey"] = token
	}
	if url := str(cfg, "callbackServerURL"); url != "" {
		meta["serverUrl"] = url
	}
	result := botReply{Session: session, History: history}
	switch provider {
	case "n8n":
		endpoint = str(cfg, "webhookUrl")
		payload = Object{"chatInput": text, "sessionId": session, "remoteJid": jid, "pushName": msg.PushName, "keyId": id, "fromMe": false, "instanceName": i.Name}
		for _, k := range []string{"apiKey", "serverUrl"} {
			if v := meta[k]; v != nil {
				payload[k] = v
			}
		}
		if user, pass := str(cfg, "basicAuthUser"), str(cfg, "basicAuthPass"); user != "" && pass != "" {
			headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
		}
	case "flowise":
		endpoint = str(cfg, "apiUrl")
		meta["messageId"] = id
		payload = Object{"question": text, "overrideConfig": Object{"sessionId": session, "vars": meta}}
		if key := str(cfg, "apiKey"); key != "" {
			headers["Authorization"] = "Bearer " + key
		}
	case "dify":
		endpoint = strings.TrimRight(str(cfg, "apiUrl"), "/")
		kind := str(cfg, "botType")
		if kind == "textGenerator" {
			endpoint += "/completion-messages"
			meta["query"] = text
			payload = Object{"inputs": meta, "response_mode": "blocking", "user": jid}
		} else if kind == "workflow" {
			endpoint += "/workflows/run"
			meta["query"] = text
			payload = Object{"inputs": meta, "response_mode": "blocking", "user": jid}
		} else {
			endpoint += "/chat-messages"
			payload = Object{"inputs": meta, "query": text, "response_mode": "blocking", "user": jid}
			if session != jid && session != "" {
				payload["conversation_id"] = session
			}
			if kind == "agent" {
				payload["response_mode"] = "streaming"
			}
		}
		headers["Authorization"] = "Bearer " + str(cfg, "apiKey")
	case "connectAI":
		endpoint = str(cfg, "agentUrl")
		payload = Object{"jsonrpc": "2.0", "id": uuid.NewString(), "method": "message/send", "params": Object{"contextId": session, "message": Object{"role": "user", "parts": []Object{{"type": "text", "text": text}}, "messageId": id, "metadata": Object{"messageKey": msg.Key}}, "metadata": meta}}
		headers["x-api-key"] = str(cfg, "apiKey")
	case "connectBot":
		endpoint = str(cfg, "apiUrl")
		meta["sessionId"] = session
		payload = Object{"inputs": meta, "query": text, "user": jid}
		if session != jid && session != "" {
			payload["conversation_id"] = session
		}
		if key := str(cfg, "apiKey"); key != "" {
			headers["Authorization"] = "Bearer " + key
		}
	case "typebot":
		endpoint = strings.TrimRight(str(cfg, "url"), "/")
		if session == "" || session == jid || manualStart {
			endpoint += "/api/v1/typebots/" + url.PathEscape(str(cfg, "typebot")) + "/startChat"
			for k, v := range asObject(cfg["prefilledVariables"]) {
				meta[k] = v
			}
			payload = Object{"prefilledVariables": meta}
			if text != "" {
				payload["message"] = text
			}
		} else {
			endpoint += "/api/v1/sessions/" + url.PathEscape(session) + "/continueChat"
			payload = Object{"message": text}
		}
	case "openai":
		endpoint = "https://api.openai.com/v1/chat/completions"
		headers["Authorization"] = "Bearer " + str(cfg, "apiKey")
		messages := []Object{}
		for _, pair := range [][2]string{{"systemMessages", "system"}, {"assistantMessages", "assistant"}, {"userMessages", "user"}} {
			for _, v := range list(cfg, pair[0]) {
				messages = append(messages, Object{"role": pair[1], "content": v})
			}
		}
		messages = append(messages, history...)
		messages = append(messages, Object{"role": "user", "content": text})
		max := intv(cfg, "maxTokens")
		if max <= 0 {
			max = 500
		}
		payload = Object{"model": str(cfg, "model"), "messages": messages, "max_tokens": max}
	default:
		return result, ErrUnsupported
	}
	raw, e := request(ctx, "POST", endpoint, headers, payload)
	if e != nil {
		return result, e
	}
	if provider == "dify" && str(cfg, "botType") == "agent" {
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 64<<10), 2<<20)
		var answer strings.Builder
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var v Object
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &v) == nil {
				if str(v, "event") == "agent_message" || str(v, "event") == "message" {
					answer.WriteString(str(v, "answer"))
					if x := str(v, "conversation_id"); x != "" {
						result.Session = x
					}
				}
			}
		}
		if scanner.Err() != nil {
			return result, scanner.Err()
		}
		result.Text = answer.String()
		return result, nil
	}
	v, e := botText(raw)
	if e != nil {
		return result, e
	}
	result.Raw = v
	switch provider {
	case "n8n":
		result.Text = botField(v, "output", "answer")
	case "flowise":
		result.Text = str(v, "text")
	case "dify":
		result.Text = str(v, "answer")
		if x := str(v, "conversation_id"); x != "" {
			result.Session = x
		}
		if str(cfg, "botType") == "workflow" {
			result.Text = botField(asObject(asObject(v["data"])["outputs"]), "text", "answer", "output")
		}
	case "connectBot":
		result.Text = str(v, "message")
		if x := str(v, "conversation_id"); x != "" {
			result.Session = x
		}
	case "connectAI":
		r := asObject(v["result"])
		if x := str(r, "contextId"); x != "" {
			result.Session = x
		}
		for _, art := range objectArray(r["artifacts"]) {
			for _, part := range objectArray(asObject(art)["parts"]) {
				if str(asObject(part), "type") == "text" {
					result.Text += str(asObject(part), "text")
				}
			}
		}
		if result.Text == "" {
			for _, part := range objectArray(asObject(r["message"])["parts"]) {
				if str(asObject(part), "type") == "text" {
					result.Text += str(asObject(part), "text")
				}
			}
		}
	case "typebot":
		if x := str(v, "sessionId"); x != "" {
			result.Session = x
		}
		if result.Session == "" || result.Session == jid {
			return result, errors.New("TYPEBOT_SESSION_MISSING")
		}
		var parts []string
		for _, entry := range objectArray(v["messages"]) {
			m := asObject(entry)
			if str(m, "type") == "text" {
				parts = append(parts, typebotRichText(m["content"]))
			}
		}
		result.Text = strings.Join(parts, "\n")
	case "openai":
		choices := objectArray(v["choices"])
		if len(choices) > 0 {
			result.Text = str(asObject(asObject(choices[0])["message"]), "content")
		}
		if result.Text != "" {
			result.History = append(history, Object{"role": "user", "content": text}, Object{"role": "assistant", "content": result.Text})
			if len(result.History) > 10 {
				result.History = result.History[len(result.History)-10:]
			}
		}
	}
	if len(result.Text) > 32768 {
		return result, errors.New("CHATBOT_REPLY_TOO_LARGE")
	}
	return result, nil
}
