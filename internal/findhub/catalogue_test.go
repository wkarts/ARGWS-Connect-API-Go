package findhub

import (
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// Synthetic fixtures reflect the wire shape of the Node reference, not actual accounts.
func msg(n protowire.Number, v ...[]byte) []byte {
	var payload []byte
	for _, p := range v {
		payload = append(payload, p...)
	}
	return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), payload)
}
func strField(n protowire.Number, s string) []byte { return msg(n, []byte(s)) }
func varField(n protowire.Number, v uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, n, protowire.VarintType), v)
}
func catalogueFixture(id, name string, seconds uint64) []byte {
	idf := msg(1, varField(2, 2), msg(3, msg(1, strField(1, id))))
	registration := msg(1, msg(2, strField(1, name), varField(2, 20)))
	return append(msg(2, idf, msg(4, registration), strField(5, name)), msg(4, varField(1, seconds))...)
}

func TestReferenceDeviceListWire(t *testing.T) {
	const id = "11111111-2222-3333-4444-555555555555"
	b, e := EncodeDeviceListRequest(id, CatalogSpot)
	if e != nil || hex.EncodeToString(b) != "0a2808021a2431313131313131312d323232322d333333332d343434342d353535353535353535353535" {
		t.Fatalf("reference wire differs: %x, %v", b, e)
	}
	for _, c := range []Catalog{CatalogAndroid, CatalogAuto, CatalogFastPair, CatalogSupervised} {
		b, e = EncodeDeviceListRequest("req", c)
		if e != nil || hex.EncodeToString(b) != "0a0708"+hex.EncodeToString([]byte{byte(c)})+"1a03726571" {
			t.Fatalf("selector %d: %x", c, b)
		}
	}
	if _, e := EncodeDeviceListRequest("req", 99); e == nil {
		t.Fatal("unsupported selector accepted")
	}
}

func TestLegacyReferenceMetadata(t *testing.T) {
	// This exact synthetic fixture is from the existing Node protocol contract.
	raw, e := hex.DecodeString("0a2810021a240a0f0a0d63616e6f6e2d7072696d6172790a110a0f63616e6f6e2d7365636f6e6461727922c2010a8401120210099a01500a176964656e746974792d7365637265742d66697874757265180722136163636f756e742d6b65792d66697874757265420608e4e1dcd5065a167075626c69632d616464726573732d66697874757265a2010e4578616d706c65204d6f746f7273aa0106413142324333b80180e1dcd506920209547261636b6572205812061a04220248031a190a116f776e6572406578616d706c652e636f6d1001180120011a160a12736861726564406578616d706c652e636f6d10012a0f57616c6c61636520547261636b657232200a1e68747470733a2f2f696d672e6578616d706c652f6465766963652e706e67")
	if e != nil {
		t.Fatal(e)
	}
	devices, e := DecodeDevicesList(msg(2, raw))
	if e != nil || len(devices) != 2 {
		t.Fatalf("unexpected metadata result: %d, %v", len(devices), e)
	}
	d := devices[0]
	if !reflect.DeepEqual(d.CanonicalIDs, []string{"canon-primary", "canon-secondary"}) || d.GoogleDeviceID != "canon-primary" || d.IdentifierType != "SPOT" || d.DeviceType != "CAR" || d.Name != "Wallace Tracker" || d.Manufacturer != "Example Motors" || d.Model != "Tracker X" || d.FastPairModelID != "A1B2C3" || d.OwnerKeyVersion != 7 || d.NetworkAggregationMinReports != 3 || d.PairedAt == nil || *d.PairedAt != "2026-09-26T02:40:00.000Z" || d.SecretsCreatedAt == nil || *d.SecretsCreatedAt != "2026-09-26T02:41:40.000Z" {
		t.Fatal("legacy metadata parity mismatch")
	}
	if d.IdentityKeyFingerprint != "c45b801ba4aec1e55f00b768e888f15a1178a8f982d615454822034dec1c568a" || d.AccountKeyFingerprint != "df5769597d190595cc97400a70ce0a15176afd3ccfd8ba808552037a320ea1eb" || d.PublicAddressFingerprint != "1217d815a04e9952f1b8091e09107625e2ede718f90a3590cada3dd9e0e927ec" {
		t.Fatal("fingerprint mismatch")
	}
	if len(d.AccessInformation) != 2 || !d.AccessInformation[0].IsOwner || !d.AccessInformation[0].ThisAccount || d.AccessInformation[1].IsOwner {
		t.Fatal("access evidence mismatch")
	}
	jsonb, _ := json.Marshal(devices)
	for _, secret := range []string{"identity-secret-fixture", "account-key-fixture", "public-address-fixture"} {
		if strings.Contains(string(jsonb), secret) {
			t.Fatal("raw enrollment material disclosed")
		}
	}
}
func TestModernAndSupervisedMetadata(t *testing.T) {
	modern := msg(2,
		msg(1, msg(1, varField(1, 123456789), msg(2, msg(1, strField(1, "device-test-uuid")))), varField(2, 1)),
		msg(3, msg(2, varField(1, 1780000000)), strField(3, "MODEL-TEST"), strField(4, "Example"), strField(5, "codename"), strField(6, "Carrier"), strField(7, "490154203237518"),
			msg(10, varField(1, 1790457000)), varField(20, 262434029), varField(21, 36),
			msg(26, msg(1, msg(2, strField(1, "Test Phone"), varField(2, 20), varField(11, 3)), msg(19, strField(1, "encrypted-fixture"), varField(3, 1)), strField(21, "example_global"))), varField(40, 2)),
		strField(5, "Test Phone"), msg(12, varField(1, 1790458403)), strField(13, "opaque-test"))
	supervised := msg(2, msg(1, msg(1, varField(1, 555)), varField(2, 6)), msg(3, strField(3, "FAMILY-MODEL"), varField(21, 35), msg(32, varField(1, 53)), msg(38, strField(1, "https://example.invalid/family"), strField(2, "Fixture member"))), strField(13, "family-opaque"))
	out, e := DecodeDevicesList(append(modern, supervised...))
	if e != nil || len(out) != 2 {
		t.Fatalf("catalogue error: %v", e)
	}
	d, f := out[0], out[1]
	if d.GoogleDeviceID != "device-test-uuid" || d.DeviceType != "PHONE" || d.IdentifierType != "ANDROID" || d.IMEI != "490154203237518" || d.AndroidDeviceNumericID != "123456789" || d.ProductName != "example_global" || d.BatteryTier != "HIGH" || d.BatteryTierSource != "registration.2.11" || d.GMSCoreVersionCode != 262434029 || !d.LocateSupported {
		t.Fatal("modern metadata mismatch")
	}
	if f.GoogleDeviceID != "metadata:family-opaque" || f.IdentifierType != "SUPERVISED_ANDROID" || len(f.CanonicalIDs) != 0 || f.LocateSupported || !f.FamilyLinkManaged || f.ProviderFlags["32.1"] != 53 || f.BatteryTier != "" {
		t.Fatal("supervised metadata mismatch")
	}
}
func TestMalformedCatalogueFailsClosed(t *testing.T) {
	for _, b := range [][]byte{{0}, {0x12, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}, {0x0b}, {0x12, 0x01, 0xff}, msg(2, msg(1, msg(3, msg(1, strField(1, string([]byte{0xff}))))))} {
		if out, e := DecodeDevicesList(b); e == nil || out != nil {
			t.Fatalf("malformed catalogue accepted: %x", b)
		}
	}
	if out, e := DecodeDevicesList(make([]byte, maxCatalogueBytes+1)); e == nil || out != nil {
		t.Fatal("oversized response accepted")
	}
}

func FuzzDecodeDevicesList(f *testing.F) {
	f.Add(catalogueFixture("fixture-device", "Fixture", 100))
	f.Add([]byte{0x12, 0x01, 0xff})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := DecodeDevicesList(data)
		if err != nil && out != nil {
			t.Fatal("partial unsafe catalogue after parse error")
		}
		if len(out) > maxDevices {
			t.Fatal("device limit exceeded")
		}
	})
}
