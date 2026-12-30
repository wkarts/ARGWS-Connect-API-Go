package findhub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ServiceTokenSource must supply a valid ADM service token for the explicitly
// linked, authorized Google account. This package never extracts credentials,
// opens a browser, or bypasses account authentication.
type ServiceTokenSource interface {
	ADMServiceToken(context.Context) (string, error)
}

const novaCatalogueEndpoint = "https://android.googleapis.com/nova/nbe_list_devices"

type NovaClient struct {
	auth   ServiceTokenSource
	client *http.Client
}

func NewNovaClient(auth ServiceTokenSource) (*NovaClient, error) {
	if auth == nil {
		return nil, errors.New("Find Hub account authorization required")
	}
	return &NovaClient{
		auth: auth,
		client: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Find Hub redirect blocked") },
		},
	}, nil
}

type CatalogueFailure struct {
	Selector   Catalog
	StatusCode int
}
type CatalogueResult struct {
	Devices  []Device
	Failures []CatalogueFailure
}
type catalogueResponse struct {
	selector Catalog
	devices  []Device
	status   int
	err      error
}

func (c *NovaClient) fetch(ctx context.Context, token string, selector Catalog) catalogueResponse {
	result := catalogueResponse{selector: selector}
	requestID := uuid.NewString()
	payload, err := EncodeDeviceListRequest(requestID, selector)
	if err != nil {
		result.err = err
		return result
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, novaCatalogueEndpoint, bytes.NewReader(payload))
	if err != nil {
		result.err = errors.New("Find Hub request unavailable")
		return result
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept-Language", "en-US")
	req.Header.Set("User-Agent", "ConnectApiGo/0.6.25")
	resp, err := c.client.Do(req)
	if err != nil {
		result.err = errors.New("Find Hub catalogue unavailable")
		return result
	}
	defer resp.Body.Close()
	result.status = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		result.err = fmt.Errorf("Find Hub catalogue rejected (HTTP %d)", resp.StatusCode)
		return result
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogueBytes+1))
	if err != nil || len(raw) > maxCatalogueBytes {
		result.err = errors.New("Find Hub catalogue exceeds limit or is unreadable")
		return result
	}
	result.devices, result.err = DecodeDevicesList(raw)
	return result
}

// ListDevices inventories only the account represented by the supplied
// authorized service token. The primary SPOT selector has priority for
// duplicate metadata; complementary selectors preserve catalogue discovery
// when SPOT is unavailable. A failed selector cannot imply an empty device
// inventory; callers must heed Failures before deleting stored devices.
func (c *NovaClient) ListDevices(ctx context.Context) (CatalogueResult, error) {
	var out CatalogueResult
	if c == nil || c.auth == nil || c.client == nil {
		return out, errors.New("Find Hub account authorization required")
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	token, err := c.auth.ADMServiceToken(ctx)
	if err != nil {
		var auth *AuthFailure
		if errors.As(err, &auth) {
			return out, auth
		}
		return out, errors.New("Find Hub account authorization required")
	}
	if token == "" || len(token) > 8192 || strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r >= 127 }) >= 0 {
		return out, errors.New("Find Hub account authorization required")
	}
	primary := c.fetch(ctx, token, CatalogSpot)
	// An authorization rejection or rate limit is not a signal to probe
	// further account catalogue selectors. Do not retry or evade it.
	if primary.status == http.StatusUnauthorized || primary.status == http.StatusForbidden || primary.status == http.StatusTooManyRequests {
		if primary.status == http.StatusUnauthorized || primary.status == http.StatusForbidden {
			return out, &AuthFailure{Code: "invalid_credentials", Status: primary.status}
		}
		return out, &AuthFailure{Code: "rate_limited", Status: primary.status}
	}
	selectors := []Catalog{CatalogAndroid, CatalogAuto, CatalogFastPair, CatalogSupervised}
	responses := make([]catalogueResponse, len(selectors)+1)
	responses[0] = primary
	var wait sync.WaitGroup
	for i, selector := range selectors {
		wait.Add(1)
		go func(index int, cat Catalog) {
			defer wait.Done()
			responses[index+1] = c.fetch(ctx, token, cat)
		}(i, selector)
	}
	wait.Wait()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	for _, r := range responses {
		if r.status == http.StatusUnauthorized || r.status == http.StatusForbidden {
			return out, &AuthFailure{Code: "invalid_credentials", Status: r.status}
		}
	}
	newest := map[string]string{}
	available := 0
	for _, r := range responses {
		if r.err != nil {
			out.Failures = append(out.Failures, CatalogueFailure{Selector: r.selector, StatusCode: r.status})
			continue
		}
		available++
		for _, d := range r.devices {
			if d.ProviderResponseAt != nil && *d.ProviderResponseAt > newest[d.GoogleDeviceID] {
				newest[d.GoogleDeviceID] = *d.ProviderResponseAt
			}
		}
	}
	if available == 0 {
		for _, failure := range out.Failures {
			if failure.StatusCode == http.StatusTooManyRequests {
				return CatalogueResult{}, &AuthFailure{Code: "rate_limited", Status: failure.StatusCode}
			}
		}
		return CatalogueResult{}, &AuthFailure{Code: "service_unavailable"}
	}
	out.Devices = make([]Device, 0)
	byID := map[string]int{}
	ordered := append(append([]catalogueResponse{}, responses[1:]...), primary)
	for _, r := range ordered {
		if r.err != nil {
			continue
		}
		for _, d := range r.devices {
			if t := newest[d.GoogleDeviceID]; t != "" {
				d.ProviderResponseAt = &t
			}
			if index, ok := byID[d.GoogleDeviceID]; ok {
				out.Devices[index] = d
				continue
			}
			if len(out.Devices) >= maxDevices {
				return CatalogueResult{}, errors.New("Find Hub combined catalogue exceeds limit")
			}
			byID[d.GoogleDeviceID] = len(out.Devices)
			out.Devices = append(out.Devices, d)
		}
	}
	return out, nil
}
