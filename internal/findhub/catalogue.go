// Package findhub implements native protocol components of Connect|API's
// Find Hub integration. It is not itself an authenticated account service.
package findhub

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
)

const (
	maxCatalogueBytes = 4 << 20
	maxFields         = 65536
	maxDevices        = 10000
)

var errMalformed = errors.New("invalid Find Hub catalogue protobuf")

type Catalog uint64

const (
	CatalogAndroid    Catalog = 1
	CatalogSpot       Catalog = 2
	CatalogAuto       Catalog = 4
	CatalogFastPair   Catalog = 5
	CatalogSupervised Catalog = 7
)

// EncodeDeviceListRequest mirrors the existing Node connector's request.
// No network or account action is performed by encoding.
func EncodeDeviceListRequest(requestID string, catalog Catalog) ([]byte, error) {
	if requestID == "" || len(requestID) > 128 || !utf8.ValidString(requestID) {
		return nil, errors.New("invalid Find Hub request identifier")
	}
	switch catalog {
	case CatalogAndroid, CatalogSpot, CatalogAuto, CatalogFastPair, CatalogSupervised:
	default:
		return nil, errors.New("unsupported Find Hub catalogue selector")
	}
	var payload []byte
	payload = protowire.AppendTag(payload, 1, protowire.VarintType)
	payload = protowire.AppendVarint(payload, uint64(catalog))
	payload = protowire.AppendTag(payload, 3, protowire.BytesType)
	payload = protowire.AppendString(payload, requestID)
	return protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), payload), nil
}

type field struct {
	number protowire.Number
	kind   protowire.Type
	data   []byte
	scalar uint64
}
type message []field
type decoder struct {
	err       error
	remaining int
}

func (d *decoder) parse(raw []byte) message {
	if d.err != nil {
		return nil
	}
	var fields message
	for len(raw) > 0 {
		if d.remaining == 0 {
			d.err = errMalformed
			return nil
		}
		d.remaining--
		num, kind, n := protowire.ConsumeTag(raw)
		if n < 0 || !num.IsValid() {
			d.err = errMalformed
			return nil
		}
		raw = raw[n:]
		f := field{number: num, kind: kind}
		switch kind {
		case protowire.VarintType:
			f.scalar, n = protowire.ConsumeVarint(raw)
		case protowire.BytesType:
			f.data, n = protowire.ConsumeBytes(raw)
		case protowire.Fixed32Type:
			var v uint32
			v, n = protowire.ConsumeFixed32(raw)
			f.scalar = uint64(v)
		case protowire.Fixed64Type:
			f.scalar, n = protowire.ConsumeFixed64(raw)
		default:
			d.err = errMalformed
			return nil
		}
		if n < 0 || n > len(raw) {
			d.err = errMalformed
			return nil
		}
		raw = raw[n:]
		fields = append(fields, f)
	}
	return fields
}
func (m message) first(num protowire.Number, kind protowire.Type) (field, bool) {
	for _, f := range m {
		if f.number == num && f.kind == kind {
			return f, true
		}
	}
	return field{}, false
}
func (m message) data(n protowire.Number) []byte {
	f, _ := m.first(n, protowire.BytesType)
	return f.data
}
func (m message) number(n protowire.Number) uint64 {
	f, _ := m.first(n, protowire.VarintType)
	return f.scalar
}
func (m message) repeated(n protowire.Number) [][]byte {
	var result [][]byte
	for _, f := range m {
		if f.number == n && f.kind == protowire.BytesType {
			result = append(result, f.data)
		}
	}
	return result
}
func (d *decoder) str(m message, n protowire.Number) string {
	b := m.data(n)
	if !utf8.Valid(b) {
		d.err = errMalformed
		return ""
	}
	return string(b)
}
func firstString(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
func fingerprint(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (d *decoder) timestamp(m message) *string {
	sec, nanos := m.number(1), m.number(2)
	if sec == 0 {
		return nil
	}
	if sec > 253402300799 || nanos >= 1e9 {
		d.err = errMalformed
		return nil
	}
	s := time.Unix(int64(sec), int64(nanos)).UTC().Format("2006-01-02T15:04:05.000Z")
	return &s
}
func (d *decoder) unixTime(seconds uint64) *string {
	if seconds == 0 {
		return nil
	}
	if seconds > 253402300799 {
		d.err = errMalformed
		return nil
	}
	s := time.Unix(int64(seconds), 0).UTC().Format("2006-01-02T15:04:05.000Z")
	return &s
}

type Access struct {
	Email       string `json:"email,omitempty"`
	HasAccess   bool   `json:"hasAccess"`
	IsOwner     bool   `json:"isOwner"`
	ThisAccount bool   `json:"thisAccount"`
}
type Capability struct {
	ActionField uint32 `json:"actionField"`
	State       uint64 `json:"state"`
}

// Device is provider metadata only. No raw enrollment keys, location reports,
// authentication tokens or speculative position/battery percentages are retained.
type Device struct {
	GoogleDeviceID         string            `json:"googleDeviceId"`
	CanonicalIDs           []string          `json:"canonicalIds"`
	Name                   string            `json:"name"`
	IdentifierType         string            `json:"identifierType"`
	DeviceType             string            `json:"deviceType"`
	Manufacturer           string            `json:"manufacturer,omitempty"`
	Model                  string            `json:"model,omitempty"`
	DeviceCodename         string            `json:"deviceCodename,omitempty"`
	ProductName            string            `json:"productName,omitempty"`
	Carrier                string            `json:"carrier,omitempty"`
	IMEI                   string            `json:"imei,omitempty"`
	AndroidDeviceNumericID string            `json:"androidDeviceNumericId,omitempty"`
	ProviderOpaqueID       string            `json:"providerOpaqueId,omitempty"`
	ProviderRegisteredAt   *string           `json:"providerRegisteredAt"`
	ProviderStatusAt       *string           `json:"providerStatusAt"`
	ProviderResponseAt     *string           `json:"providerResponseAt"`
	GMSCoreVersionCode     uint64            `json:"gmsCoreVersionCode,omitempty"`
	AndroidSDKVersion      uint64            `json:"androidSdkVersion,omitempty"`
	FamilyLinkManaged      bool              `json:"familyLinkManaged"`
	FamilyLinkMemberName   string            `json:"familyLinkMemberName,omitempty"`
	FamilyLinkURL          string            `json:"familyLinkUrl,omitempty"`
	ProviderCapabilities   []Capability      `json:"providerCapabilities"`
	ProviderFlags          map[string]uint64 `json:"providerFlags"`
	BatteryTier            string            `json:"batteryTier,omitempty"`
	BatteryTierSource      string            `json:"batteryTierSource,omitempty"`
	// True only denotes a canonical identifier in the provider catalogue.
	// It does not authorize a locate action or imply a working native transport.
	LocateSupported              bool     `json:"locateSupported"`
	FastPairModelID              string   `json:"fastPairModelId,omitempty"`
	PairedAt                     *string  `json:"pairedAt"`
	AccessInformation            []Access `json:"accessInformation"`
	ImageURL                     string   `json:"imageUrl,omitempty"`
	OwnerKeyVersion              uint64   `json:"ownerKeyVersion"`
	IdentityKeyFingerprint       string   `json:"identityKeyFingerprint,omitempty"`
	AccountKeyFingerprint        string   `json:"accountKeyFingerprint,omitempty"`
	PublicAddressFingerprint     string   `json:"publicAddressFingerprint,omitempty"`
	SecretsCreatedAt             *string  `json:"secretsCreatedAt"`
	NetworkAggregationMinReports uint64   `json:"networkAggregationMinReports,omitempty"`
}

var deviceTypes = map[uint64]string{1: "BEACON", 2: "HEADPHONES", 3: "KEYS", 4: "WATCH", 5: "WALLET", 7: "BAG", 8: "LAPTOP", 9: "CAR", 10: "REMOTE_CONTROL", 11: "BADGE", 12: "BIKE", 13: "CAMERA", 14: "CAT", 15: "CHARGER", 16: "CLOTHING", 17: "DOG", 18: "NOTEBOOK", 19: "PASSPORT", 20: "PHONE", 21: "SPEAKER", 22: "TABLET", 23: "TOY", 24: "UMBRELLA", 25: "STYLUS", 26: "EARBUDS"}

func validIMEI(s string) string {
	if len(s) != 15 {
		return ""
	}
	sum := 0
	for i := 0; i < 15; i++ {
		if s[i] < '0' || s[i] > '9' {
			return ""
		}
		if i == 14 {
			if (10-sum%10)%10 == int(s[i]-'0') {
				return s
			}
			return ""
		}
		v := int(s[i] - '0')
		if i%2 == 1 {
			v *= 2
			if v > 9 {
				v -= 9
			}
		}
		sum += v
	}
	return ""
}

func (d *decoder) metadata(metadata message) []Device {
	identifier := d.parse(metadata.data(1))
	status := d.parse(metadata.data(3))
	legacy := metadata.data(4)
	info := legacy
	if info == nil {
		info = status.data(26)
	}
	information := d.parse(info)
	registration := d.parse(information.data(1))
	description := d.parse(registration.data(2))
	secrets := d.parse(registration.data(19))
	phone := d.parse(identifier.data(1))
	family := d.parse(status.data(38))
	image := d.parse(metadata.data(6))
	ids := make([]string, 0)
	seen := map[string]bool{}
	for _, c := range [][]byte{phone.data(2), identifier.data(3)} {
		for _, raw := range d.parse(c).repeated(1) {
			id := d.str(d.parse(raw), 1)
			if id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	familyURL := d.str(family, 1)
	idType := "UNKNOWN"
	switch identifier.number(2) {
	case 1:
		idType = "ANDROID"
	case 2:
		idType = "SPOT"
	case 6:
		idType = "SUPERVISED_ANDROID"
	default:
		if familyURL != "" {
			idType = "SUPERVISED_ANDROID"
		}
	}
	opaque := d.str(metadata, 13)
	numericID := ""
	if f, ok := phone.first(1, protowire.VarintType); ok {
		numericID = strconv.FormatUint(f.scalar, 10)
	}
	stableIDs := ids
	if len(ids) == 0 {
		if opaque != "" {
			stableIDs = []string{"metadata:" + opaque}
		} else if numericID != "" {
			stableIDs = []string{"android:" + numericID}
		}
	}
	typ := deviceTypes[description.number(2)]
	if typ == "" {
		typ = "UNKNOWN"
		if description.number(2) != 0 {
			typ = "TRACKER"
		}
	}
	access := make([]Access, 0)
	for _, raw := range information.repeated(3) {
		a := d.parse(raw)
		access = append(access, Access{Email: d.str(a, 1), HasAccess: a.number(2) != 0, IsOwner: a.number(3) != 0, ThisAccount: a.number(4) != 0})
	}
	caps := make([]Capability, 0)
	for _, raw := range metadata.repeated(2) {
		entry := d.parse(raw)
		action := d.parse(entry.data(1))
		if len(action) > 0 {
			caps = append(caps, Capability{uint32(action[0].number), entry.number(2)})
		}
	}
	flags := map[string]uint64{}
	for _, n := range []protowire.Number{11, 12, 13, 14, 15, 16, 17, 18, 19, 22, 25, 37, 40} {
		if f, ok := status.first(n, protowire.VarintType); ok {
			flags[strconv.Itoa(int(n))] = f.scalar
		}
	}
	if f, ok := d.parse(status.data(32)).first(1, protowire.VarintType); ok {
		flags["32.1"] = f.scalar
	}
	for _, n := range []protowire.Number{11, 14} {
		if f, ok := description.first(n, protowire.VarintType); ok {
			flags["registration.2."+strconv.Itoa(int(n))] = f.scalar
		}
	}
	field21 := d.str(registration, 21)
	product, fastPair, tier, tierSource := "", "", "", ""
	if legacy == nil || typ == "PHONE" {
		product = field21
	} else {
		fastPair = field21
	}
	if typ == "PHONE" {
		switch description.number(11) {
		case 1:
			tier = "LOW"
		case 2:
			tier = "MEDIUM"
		case 3:
			tier = "HIGH"
		}
		if tier != "" {
			tierSource = "registration.2.11"
		}
	}
	var paired uint64
	var minReports uint64
	if legacy != nil {
		paired = registration.number(23)
		location := d.parse(information.data(2))
		reports := d.parse(location.data(3))
		minReports = d.parse(reports.data(4)).number(9)
	}
	base := Device{
		CanonicalIDs: ids, Name: firstString(d.str(metadata, 5), d.str(description, 1), d.str(status, 3), d.str(registration, 34), "Google Find Hub device"),
		IdentifierType: idType, DeviceType: typ, Manufacturer: firstString(d.str(status, 4), d.str(registration, 20)),
		Model: firstString(d.str(status, 3), d.str(registration, 34)), DeviceCodename: d.str(status, 5), ProductName: product,
		Carrier: d.str(status, 6), IMEI: validIMEI(d.str(status, 7)), AndroidDeviceNumericID: numericID, ProviderOpaqueID: opaque,
		ProviderRegisteredAt: d.timestamp(d.parse(status.data(2))), ProviderStatusAt: d.timestamp(d.parse(status.data(10))),
		ProviderResponseAt: d.timestamp(d.parse(metadata.data(12))), GMSCoreVersionCode: status.number(20), AndroidSDKVersion: status.number(21),
		FamilyLinkManaged: familyURL != "", FamilyLinkMemberName: d.str(family, 2), FamilyLinkURL: familyURL,
		ProviderCapabilities: caps, ProviderFlags: flags, BatteryTier: tier, BatteryTierSource: tierSource, LocateSupported: len(ids) > 0,
		FastPairModelID: fastPair, PairedAt: d.unixTime(paired), AccessInformation: access, ImageURL: d.str(image, 1),
		OwnerKeyVersion: secrets.number(3), IdentityKeyFingerprint: fingerprint(secrets.data(1)), AccountKeyFingerprint: fingerprint(secrets.data(4)),
		PublicAddressFingerprint: fingerprint(secrets.data(11)), SecretsCreatedAt: d.unixTime(d.parse(secrets.data(8)).number(1)),
		NetworkAggregationMinReports: minReports,
	}
	out := make([]Device, 0, len(stableIDs))
	if len(stableIDs) > maxDevices {
		d.err = errMalformed
		return nil
	}
	for _, id := range stableIDs {
		device := base
		device.GoogleDeviceID = id
		out = append(out, device)
	}
	return out
}

// DecodeDevicesList decodes a provider response with bounded wire parsing.
// Malformed records fail the catalogue instead of presenting fabricated devices.
func DecodeDevicesList(payload []byte) ([]Device, error) {
	if len(payload) > maxCatalogueBytes {
		return nil, errMalformed
	}
	d := decoder{remaining: maxFields}
	root := d.parse(payload)
	responseAt := d.timestamp(d.parse(root.data(4)))
	out := make([]Device, 0)
	for _, raw := range root.repeated(2) {
		devices := d.metadata(d.parse(raw))
		if len(out)+len(devices) > maxDevices {
			return nil, errMalformed
		}
		for _, device := range devices {
			if device.ProviderResponseAt == nil {
				device.ProviderResponseAt = responseAt
			}
			out = append(out, device)
		}
	}
	if d.err != nil {
		return nil, d.err
	}
	return out, nil
}
