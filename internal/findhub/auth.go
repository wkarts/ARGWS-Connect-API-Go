package findhub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const googleServiceAuthURL = "https://android.clients.google.com/auth"

// AuthorizedAccount is an explicitly supplied account link. It accepts only
// credentials already obtained by the account's authorized enrollment flow;
// it never reads browser cookies, redeems browser artifacts, fabricates
// check-in IDs, or attempts to satisfy an integrity/attestation challenge.
type AuthorizedAccount struct {
	email, androidID, token string
	client                  *http.Client
}

type AuthFailure struct {
	Code   string
	Status int
}

func (e *AuthFailure) Error() string {
	return fmt.Sprintf("Find Hub account authorization failed (%s)", e.Code)
}

func normalizedAccountEmail(raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) > 320 || strings.Count(email, "@") != 1 || strings.IndexFunc(email, unicode.IsSpace) >= 0 || strings.IndexFunc(email, unicode.IsControl) >= 0 {
		return ""
	}
	local, domain, _ := strings.Cut(email, "@")
	if local == "" || domain == "" || !strings.Contains(domain, ".") {
		return ""
	}
	return email
}

func validOpaqueCredential(token string) bool {
	return token != "" && len(token) <= 16384 && strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r >= 127 }) < 0
}

func NewAuthorizedAccount(email, androidID, aasToken string) (*AuthorizedAccount, error) {
	email = normalizedAccountEmail(email)
	id, e := strconv.ParseUint(androidID, 10, 64)
	if email == "" || e != nil || id == 0 || strconv.FormatUint(id, 10) != androidID || !validOpaqueCredential(aasToken) {
		return nil, &AuthFailure{Code: "invalid_credentials"}
	}
	return &AuthorizedAccount{email: email, androidID: androidID, token: aasToken, client: &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func parseAuthResponse(raw []byte) (map[string]string, error) {
	if len(raw) > 65536 || strings.HasPrefix(strings.TrimSpace(string(raw)), "<") {
		return nil, errors.New("invalid Google auth response")
	}
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok || name == "" {
			return nil, errors.New("invalid Google auth response")
		}
		if _, exists := out[name]; exists {
			return nil, errors.New("duplicate Google auth response field")
		}
		out[name] = value
	}
	return out, nil
}

func authReason(status int, fields map[string]string) string {
	if status == 429 || status >= 500 {
		return "service_unavailable"
	}
	if status >= 300 && status < 400 {
		return "interactive_auth_required"
	}
	switch strings.TrimSpace(fields["Error"]) {
	case "BadAuthentication", "InvalidToken", "ExpiredToken":
		return "invalid_credentials"
	case "NeedsBrowser", "CaptchaRequired", "InvalidSecondFactor", "WebLoginRequired":
		return "interactive_auth_required"
	case "InvalidRequest", "BadRequest", "InvalidArgument", "InvalidClient", "InvalidScope", "InvalidService", "UnsupportedService":
		return "invalid_request"
	case "MissingDroidguard", "DroidGuardRequired", "InvalidDroidGuard", "DeviceIntegrityRequired", "AttestationRequired":
		return "integrity_required"
	}
	if status < 200 || status >= 300 || fields["Error"] != "" || fields["ErrorDetail"] != "" || fields["ErrorMsg"] != "" {
		return "invalid_response"
	}
	return ""
}

// ADMServiceToken obtains a short-lived token from the existing authorized
// account. The request profile corresponds to the Node serviceToken contract;
// interactive and integrity challenges are hard failures, never retried.
func (a *AuthorizedAccount) ADMServiceToken(ctx context.Context) (string, error) {
	return a.serviceToken(ctx, "android_device_manager", "com.google.android.apps.adm")
}

func (a *AuthorizedAccount) serviceToken(ctx context.Context, scope, app string) (string, error) {
	if a == nil || a.client == nil {
		return "", &AuthFailure{Code: "authorization_required"}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Fixed scope/application mapping; caller input cannot request arbitrary privileges.
	if !(scope == "android_device_manager" && app == "com.google.android.apps.adm") && !(scope == "spot" && app == "com.google.android.gms") {
		return "", &AuthFailure{Code: "invalid_scope"}
	}
	form := url.Values{
		"accountType": {"HOSTED_OR_GOOGLE"}, "Email": {a.email}, "has_permission": {"1"},
		"EncryptedPasswd": {a.token}, "service": {"oauth2:https://www.googleapis.com/auth/" + scope}, "source": {"android"},
		"androidId": {a.androidID}, "app": {app}, "client_sig": {"38918a453d07199354f8b19af05ec6562ced5788"},
		"device_country": {"us"}, "operatorCountry": {"us"}, "lang": {"en"}, "sdk_version": {"17"}, "google_play_services_version": {"240913000"},
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, googleServiceAuthURL, strings.NewReader(form.Encode()))
	if e != nil {
		return "", &AuthFailure{Code: "invalid_request"}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "ConnectApiGo/0.6.11")
	resp, e := a.client.Do(req)
	if e != nil {
		return "", &AuthFailure{Code: "service_unavailable"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode >= 500 || resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return "", &AuthFailure{Code: authReason(resp.StatusCode, nil), Status: resp.StatusCode}
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil {
		return "", &AuthFailure{Code: "invalid_response", Status: resp.StatusCode}
	}
	fields, e := parseAuthResponse(raw)
	if e != nil {
		return "", &AuthFailure{Code: "invalid_response", Status: resp.StatusCode}
	}
	if reason := authReason(resp.StatusCode, fields); reason != "" {
		return "", &AuthFailure{Code: reason, Status: resp.StatusCode}
	}
	if fields["Email"] != "" && normalizedAccountEmail(fields["Email"]) != a.email {
		return "", &AuthFailure{Code: "account_mismatch", Status: resp.StatusCode}
	}
	if !validOpaqueCredential(fields["Auth"]) {
		return "", &AuthFailure{Code: "token_missing", Status: resp.StatusCode}
	}
	return fields["Auth"], nil
}
