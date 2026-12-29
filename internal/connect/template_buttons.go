package connect

import (
	"net/url"
	"strconv"
	"strings"
)

// Template button definitions use the internal Cloud API's common component
// vocabulary. These are local native-flow messages, not official HSM approvals.
type TemplateButton struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	URL         string `json:"url,omitempty"`
	PhoneNumber string `json:"phone_number,omitempty"`
	OTPType     string `json:"otp_type,omitempty"`
}

func templateDynamicURL(s string) bool { return strings.HasSuffix(s, "{{1}}") }
func templateButtonURL(value, suffix string) (string, error) {
	if len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n") {
		return "", bad("invalid template button URL")
	}
	if !templateDynamicURL(value) {
		if strings.ContainsAny(value, "{}") {
			return "", bad("invalid template button URL")
		}
		return value, validURL(value)
	}
	prefix := strings.TrimSuffix(value, "{{1}}")
	// The variable may only occupy a trailing path/query component, never
	// the authority (host, scheme, port or userinfo).
	base, e := url.Parse(prefix)
	if e != nil || base.Host == "" || base.User != nil || strings.ContainsAny(prefix, "{}") {
		return "", bad("invalid dynamic URL")
	}
	parsed, e := url.Parse(prefix + "fixture")
	if e != nil || parsed.Host != base.Host || parsed.Scheme != base.Scheme || parsed.User != nil {
		return "", bad("button URL variable cannot change authority")
	}
	if strings.TrimSpace(suffix) == "" || len([]rune(suffix)) > 1024 || strings.ContainsRune(suffix, 0) {
		return "", bad("dynamic URL parameter required")
	}
	result := prefix + url.PathEscape(suffix)
	actual, e := url.Parse(result)
	if e != nil || actual.Host != parsed.Host || actual.Scheme != parsed.Scheme || actual.User != nil {
		return "", bad("invalid dynamic URL")
	}
	return result, validURL(result)
}
func validateTemplateButtons(bs []TemplateButton) error {
	if len(bs) == 0 || len(bs) > 10 {
		return bad("one to ten buttons required")
	}
	replies, other := 0, 0
	for i := range bs {
		b := &bs[i]
		b.Type = strings.ToUpper(b.Type)
		if b.OTPType != "" {
			return bad("otp_type requires authentication template")
		}
		if strings.TrimSpace(b.Text) == "" || len([]rune(b.Text)) > 25 || strings.ContainsRune(b.Text, 0) {
			return bad("invalid template button text")
		}
		switch b.Type {
		case "QUICK_REPLY":
			replies++
			if b.URL != "" || b.PhoneNumber != "" {
				return bad("invalid reply button")
			}
		case "URL":
			other++
			if b.PhoneNumber != "" {
				return bad("invalid URL button")
			}
			if _, e := templateButtonURL(b.URL, "fixture"); e != nil {
				return e
			}
		case "PHONE_NUMBER":
			other++
			if b.URL != "" || !phonePattern.MatchString(b.PhoneNumber) {
				return bad("invalid phone button")
			}
		case "COPY_CODE":
			other++
			if b.URL != "" || b.PhoneNumber != "" {
				return bad("invalid copy button")
			}
		default:
			return bad("unsupported template button type")
		}
	}
	if replies > 3 || (replies > 0 && other > 0) {
		return bad("max three reply buttons; reply and action buttons cannot be mixed")
	}
	return nil
}
func compileTemplateButtons(bs []TemplateButton, args []TemplateArguments) ([]Object, error) {
	if e := validateTemplateButtons(bs); e != nil {
		return nil, e
	}
	indexed := map[int]TemplateArguments{}
	for _, a := range args {
		index, e := strconv.Atoi(a.Index)
		if e != nil || strconv.Itoa(index) != a.Index || index < 0 || index >= len(bs) {
			return nil, bad("invalid template button index")
		}
		if _, ok := indexed[index]; ok {
			return nil, bad("duplicate template button arguments")
		}
		indexed[index] = a
	}
	result := make([]Object, 0, len(bs))
	seen := map[string]bool{}
	for i, b := range bs {
		a, has := indexed[i]
		expects := b.Type == "QUICK_REPLY" || b.Type == "COPY_CODE" || (b.Type == "URL" && templateDynamicURL(b.URL))
		var p TemplateParameter
		if expects {
			subtype := strings.ToLower(b.Type)
			if !has || !strings.EqualFold(a.SubType, subtype) || len(a.Parameters) != 1 {
				return nil, bad("missing or mismatched button parameters")
			}
			p = a.Parameters[0]
			if p.Image != nil || p.Video != nil || p.Document != nil {
				return nil, bad("invalid button parameter")
			}
		} else if has {
			return nil, bad("unexpected static button parameters")
		}
		q := Object{"displayText": b.Text}
		switch b.Type {
		case "QUICK_REPLY":
			if p.Type != "payload" || !validButtonValue(p.Payload) || p.Text != "" || p.CouponCode != "" || seen[p.Payload] {
				return nil, bad("invalid or duplicate reply payload")
			}
			seen[p.Payload] = true
			q["type"] = "reply"
			q["id"] = p.Payload
		case "COPY_CODE":
			if p.Type != "coupon_code" || !validButtonValue(p.CouponCode) || p.Text != "" || p.Payload != "" {
				return nil, bad("invalid coupon code")
			}
			q["type"] = "copy"
			q["copyCode"] = p.CouponCode
		case "URL":
			if expects && (p.Type != "text" || p.Payload != "" || p.CouponCode != "") {
				return nil, bad("invalid dynamic URL parameter")
			}
			v, e := templateButtonURL(b.URL, p.Text)
			if e != nil {
				return nil, e
			}
			q["type"] = "url"
			q["url"] = v
		case "PHONE_NUMBER":
			q["type"] = "call"
			q["phoneNumber"] = b.PhoneNumber
		}
		result = append(result, q)
	}
	return result, nil
}
func validButtonValue(s string) bool {
	return strings.TrimSpace(s) != "" && len([]rune(s)) <= 256 && !strings.ContainsRune(s, 0)
}

type nativeTemplateLayout struct{ Header, Body, Footer string }
