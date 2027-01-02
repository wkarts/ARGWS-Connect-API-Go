package connect

import (
	"fmt"
	"regexp"
	"strings"
)

var localOTPCode = regexp.MustCompile(`^[A-Za-z0-9]{4,15}$`)

func hasTemplateOTP(v []TemplateComponent) bool {
	for _, c := range v {
		for _, b := range c.Buttons {
			if strings.EqualFold(b.Type, "OTP") || b.OTPType != "" {
				return true
			}
		}
	}
	return false
}
func templateCategory(t LocalTemplate) string {
	if hasTemplateOTP(t.Components) {
		return "AUTHENTICATION"
	}
	return "OPENING"
}

// Only copying a caller-supplied code is supported locally. Autofill modes
// require separate platform registration and cannot be simulated by CTA_COPY.
func validateAuthenticationTemplate(v []TemplateComponent) ([]TemplateComponent, error) {
	if len(v) < 2 || len(v) > 3 {
		return nil, bad("authentication requires BODY and one OTP button")
	}
	var body, footer, buttons *TemplateComponent
	for _, c := range v {
		c.Type = strings.ToUpper(c.Type)
		if c.Format != "" {
			return nil, bad("authentication header/media formats unsupported")
		}
		switch c.Type {
		case "BODY":
			if body != nil || len(c.Buttons) != 0 || c.CodeExpirationMinutes != nil {
				return nil, bad("invalid authentication BODY")
			}
			if c.Text != "" {
				n, e := placeholders(c.Text)
				if e != nil || n != 1 || len([]rune(c.Text)) > 4096 || strings.ContainsRune(c.Text, 0) {
					return nil, bad("authentication BODY requires code {{1}}")
				}
			}
			body = &c
		case "FOOTER":
			if footer != nil || len(c.Buttons) != 0 || c.AddSecurityRecommendation != nil || c.CodeExpirationMinutes == nil || c.Text != "" || *c.CodeExpirationMinutes < 1 || *c.CodeExpirationMinutes > 90 {
				return nil, bad("authentication FOOTER requires expiration 1–90 minutes")
			}
			footer = &c
		case "BUTTONS":
			if buttons != nil || c.Text != "" || c.AddSecurityRecommendation != nil || c.CodeExpirationMinutes != nil || len(c.Buttons) != 1 {
				return nil, bad("authentication requires exactly one OTP button")
			}
			b := c.Buttons[0]
			b.Type = strings.ToUpper(b.Type)
			b.OTPType = strings.ToUpper(b.OTPType)
			if b.Type != "OTP" || b.OTPType != "COPY_CODE" || b.URL != "" || b.PhoneNumber != "" || strings.TrimSpace(b.Text) == "" || len([]rune(b.Text)) > 25 || strings.ContainsRune(b.Text, 0) {
				return nil, bad("only OTP COPY_CODE is supported locally")
			}
			c.Buttons = []TemplateButton{b}
			buttons = &c
		default:
			return nil, bad("authentication supports BODY, optional expiration FOOTER, OTP COPY_CODE only")
		}
	}
	if body == nil || buttons == nil {
		return nil, bad("authentication BODY and OTP button required")
	}
	out := []TemplateComponent{*body}
	if footer != nil {
		out = append(out, *footer)
	}
	return append(out, *buttons), nil
}
func authenticationLayout(lang string, v []TemplateComponent) (nativeTemplateLayout, error) {
	var layout nativeTemplateLayout
	var defaultBody, warning, expiry string
	switch {
	case lang == "pt" || strings.HasPrefix(lang, "pt_"):
		defaultBody = "Seu código de verificação é {{1}}."
		warning = "Não compartilhe este código com outras pessoas."
		expiry = "Código válido por %d min."
	case lang == "en" || strings.HasPrefix(lang, "en_"):
		defaultBody = "Your verification code is {{1}}."
		warning = "Keep this code private."
		expiry = "Code valid for %d min."
	}
	for _, c := range v {
		switch c.Type {
		case "BODY":
			layout.Body = c.Text
			if layout.Body == "" {
				if defaultBody == "" {
					return layout, bad("explicit authentication body required for this language")
				}
				layout.Body = defaultBody
			}
			if c.AddSecurityRecommendation != nil && *c.AddSecurityRecommendation {
				if warning == "" {
					return layout, bad("automatic security warning unsupported for this language")
				}
				layout.Body += " " + warning
			}
		case "FOOTER":
			if expiry == "" || c.CodeExpirationMinutes == nil {
				return layout, bad("automatic expiration warning unsupported for this language")
			}
			layout.Footer = fmt.Sprintf(expiry, *c.CodeExpirationMinutes)
		}
	}
	if len([]rune(layout.Body)) > 4096 || strings.TrimSpace(layout.Body) == "" {
		return layout, bad("invalid authentication message length")
	}
	return layout, nil
}

func compileAuthenticationDelivery(t LocalTemplate, args []TemplateArguments, q Request) (string, Request, error) {
	if !phonePattern.MatchString(q.Number) || q.Delay != 0 || len(q.Mentioned) != 0 || q.MentionsEveryOne || len(q.Quoted) != 0 {
		return "", q, bad("authentication requires one individual recipient, no delay, quotes or mentions")
	}
	v, e := validateAuthenticationTemplate(t.Components)
	if e != nil {
		return "", q, e
	}
	layout, e := authenticationLayout(t.Language, v)
	if e != nil {
		return "", q, e
	}
	var code, buttonCode string
	var bodySeen, buttonSeen bool
	for _, a := range args {
		if len(a.Parameters) != 1 {
			return "", q, bad("authentication requires one code per component")
		}
		p := a.Parameters[0]
		if p.Type != "text" || !localOTPCode.MatchString(p.Text) || p.Image != nil || p.Video != nil || p.Document != nil || p.Payload != "" || p.CouponCode != "" {
			return "", q, bad("invalid authentication code parameter")
		}
		switch strings.ToLower(a.Type) {
		case "body":
			if bodySeen || a.SubType != "" || a.Index != "" {
				return "", q, bad("duplicate or invalid authentication BODY")
			}
			bodySeen = true
			code = p.Text
		case "button":
			if buttonSeen || a.Index != "0" || (!strings.EqualFold(a.SubType, "url") && !strings.EqualFold(a.SubType, "otp")) {
				return "", q, bad("invalid authentication button parameter")
			}
			buttonSeen = true
			buttonCode = p.Text
		default:
			return "", q, bad("invalid authentication component")
		}
	}
	if !bodySeen || !buttonSeen || !eq(code, buttonCode) {
		return "", q, bad("authentication body and button codes must match")
	}
	layout.Body = strings.ReplaceAll(layout.Body, "{{1}}", code)
	if len([]rune(layout.Body)) > 4096 {
		return "", q, bad("authentication message too long")
	}
	q.TemplateLayout = &layout
	q.Buttons = []Object{{"type": "copy", "displayText": v[len(v)-1].Buttons[0].Text, "copyCode": code}}
	q.Caption = ""
	return "sendButtons", q, nil
}
