package bizpack

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

func TestDecimalParseAndCompare(t *testing.T) {
	t.Run("parse_and_normalize", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"0", "0"},
			{"0.00", "0"},
			{"-0.00", "0"},
			{"+0.0", "0"},
			{"19.99", "19.99"},
			{"+19.9900", "19.99"},
			{"0019.90", "19.9"},
			{"199.00", "199"},
			{"-19.99", "-19.99"},
			{"-0.0050", "-0.005"},
			{"92233720368547758079223372036854775807.1230", "92233720368547758079223372036854775807.123"},
		}
		for _, tc := range cases {
			d, err := ParseDecimal(tc.in)
			if err != nil {
				t.Fatalf("ParseDecimal(%q) unexpected error: %v", tc.in, err)
			}
			if got := d.String(); got != tc.want {
				t.Errorf("ParseDecimal(%q).String() = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("from_scaled_int_and_format_scale", func(t *testing.T) {
		d1 := DecimalFromScaledInt(1999, 2)
		if d1.String() != "19.99" {
			t.Fatalf("DecimalFromScaledInt(1999, 2) = %q, want 19.99", d1.String())
		}
		d2 := DecimalFromScaledInt(19900, 2)
		if d2.String() != "199" {
			t.Fatalf("DecimalFromScaledInt(19900, 2).String() = %q, want 199", d2.String())
		}
		s2, err := d2.FormatScale(2)
		if err != nil || s2 != "199.00" {
			t.Fatalf("FormatScale(2) = (%q, %v), want (199.00, nil)", s2, err)
		}
		dZero := DecimalFromScaledInt(0, 2)
		if sz, err := dZero.FormatScale(2); err != nil || sz != "0.00" {
			t.Fatalf("zero FormatScale(2) = (%q, %v), want (0.00, nil)", sz, err)
		}
		dNeg := DecimalFromScaledInt(-5, 2)
		if sn, err := dNeg.FormatScale(3); err != nil || sn != "-0.050" {
			t.Fatalf("neg FormatScale(3) = (%q, %v), want (-0.050, nil)", sn, err)
		}

		dTooPrecise, err := ParseDecimal("19.999")
		if err != nil {
			t.Fatalf("ParseDecimal(19.999): %v", err)
		}
		if _, err := dTooPrecise.FormatScale(2); err == nil {
			t.Fatalf("expected FormatScale(2) on 19.999 to fail without truncation")
		}
		if _, err := d1.FormatScale(-1); err == nil {
			t.Fatalf("expected FormatScale(-1) to fail")
		}
	})

	t.Run("numeric_compare", func(t *testing.T) {
		cases := []struct {
			a, b string
			want int
		}{
			{"99.00", "199.00", -1}, // lexicographically '9' > '1', numerically 99 < 199
			{"199.00", "99.00", 1},
			{"19.9", "19.900", 0},
			{"-0.00", "0", 0},
			{"-10.50", "-2.00", -1},
			{"-2.00", "-10.50", 1},
			{"0.01", "0.009", 1},
		}
		for _, tc := range cases {
			da, err := ParseDecimal(tc.a)
			if err != nil {
				t.Fatalf("ParseDecimal(%q): %v", tc.a, err)
			}
			db, err := ParseDecimal(tc.b)
			if err != nil {
				t.Fatalf("ParseDecimal(%q): %v", tc.b, err)
			}
			if got := da.Cmp(db); got != tc.want {
				t.Errorf("Cmp(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
		}
	})

	t.Run("scale_by_int_and_overflow", func(t *testing.T) {
		dMax, _ := ParseDecimal("92233720368547758.07")
		if v, err := dMax.ScaleByInt(100); err != nil || v != math.MaxInt64 {
			t.Fatalf("MaxInt64 ScaleByInt = (%d, %v), want (%d, nil)", v, err, int64(math.MaxInt64))
		}
		dMin, _ := ParseDecimal("-92233720368547758.08")
		if v, err := dMin.ScaleByInt(100); err != nil || v != math.MinInt64 {
			t.Fatalf("MinInt64 ScaleByInt = (%d, %v), want (%d, nil)", v, err, int64(math.MinInt64))
		}
		dOver, _ := ParseDecimal("92233720368547758.08")
		if _, err := dOver.ScaleByInt(100); err == nil {
			t.Fatalf("expected int64 overflow error")
		}
		dUnder, _ := ParseDecimal("-92233720368547758.09")
		if _, err := dUnder.ScaleByInt(100); err == nil {
			t.Fatalf("expected int64 underflow error")
		}
	})

	t.Run("reject_invalid_formats", func(t *testing.T) {
		invalids := []string{
			"",
			" ",
			" 19.99",
			"19.99 ",
			"\t10",
			"NaN",
			"nan",
			"Inf",
			"+Inf",
			"-Inf",
			"1e2",
			"1E-2",
			"12.3.4",
			"+",
			"-",
			".",
			"+.",
			"-.",
			".5",
			"5.",
			"1,000.00",
			"1_000",
			"abc",
		}
		for _, bad := range invalids {
			if d, err := ParseDecimal(bad); err == nil {
				t.Errorf("ParseDecimal(%q) unexpectedly succeeded with %v", bad, d)
			}
		}
	})
}

func loadKpMallRegistry(t *testing.T) *Registry {
	t.Helper()
	p, err := LoadDir(os.DirFS("testdata/kp-mall"))
	if err != nil {
		t.Fatalf("LoadDir(testdata/kp-mall): %v", err)
	}
	reg, err := NewRegistry(p)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	return reg
}

func TestCodecMoneyFenPrecision(t *testing.T) {
	reg := loadKpMallRegistry(t)

	roundTrips := []struct {
		domain string
		wire   int64
	}{
		{"19.99", 1999},
		{"0.01", 1},
		{"0.00", 0},
		{"199.00", 19900},
		{"-19.99", -1999},
	}
	for _, tc := range roundTrips {
		gotWire, err := reg.EncodeValue("mall.money_fen", tc.domain)
		if err != nil {
			t.Fatalf("EncodeValue(%q): %v", tc.domain, err)
		}
		wInt, ok := gotWire.(int64)
		if !ok || wInt != tc.wire {
			t.Fatalf("EncodeValue(%q) = %#v (%T), want int64(%d)", tc.domain, gotWire, gotWire, tc.wire)
		}

		gotDomain, err := reg.DecodeValue("mall.money_fen", tc.wire)
		if err != nil {
			t.Fatalf("DecodeValue(%d): %v", tc.wire, err)
		}
		if gotDomain != tc.domain {
			t.Fatalf("DecodeValue(%d) = %#v, want %q", tc.wire, gotDomain, tc.domain)
		}
	}

	// Encode also accepts Decimal value and pads unscaled integer strings on decode.
	decVal, _ := ParseDecimal("199")
	if w, err := reg.EncodeValue("mall.money_fen", decVal); err != nil || w != int64(19900) {
		t.Fatalf("EncodeValue(Decimal(199)) = (%#v, %v), want (19900, nil)", w, err)
	}

	// Decode accepts int, uint64, and exact integer json.Number.
	for _, wireInput := range []any{int(1999), uint64(1999), json.Number("1999")} {
		got, err := reg.DecodeValue("mall.money_fen", wireInput)
		if err != nil || got != "19.99" {
			t.Fatalf("DecodeValue(%#v [%T]) = (%#v, %v), want (\"19.99\", nil)", wireInput, wireInput, got, err)
		}
	}

	// Refuse silent truncation when precision exceeds scale: 2 / factor: 100.
	if _, err := reg.EncodeValue("mall.money_fen", "19.999"); err == nil {
		t.Fatalf("expected EncodeValue(\"19.999\") to fail under scale=2, factor=100")
	}

	// Refuse float64 / float32 / non-integer json.Number to prevent IEEE-754 pollution.
	for _, badDomain := range []any{float64(19.99), float32(19.99), 1999, nil} {
		if _, err := reg.EncodeValue("mall.money_fen", badDomain); err == nil {
			t.Errorf("EncodeValue(%#v [%T]) should fail", badDomain, badDomain)
		}
	}
	for _, badWire := range []any{float64(1999), float32(1999), json.Number("1999.0"), "1999", nil} {
		if _, err := reg.DecodeValue("mall.money_fen", badWire); err == nil {
			t.Errorf("DecodeValue(%#v [%T]) should fail", badWire, badWire)
		}
	}
}

func TestCodecEnumBoolAndDatetime(t *testing.T) {
	reg := loadKpMallRegistry(t)

	t.Run("enum_sale_status", func(t *testing.T) {
		if got, err := reg.DecodeValue("mall.sale_status", 1); err != nil || got != "on_sale" {
			t.Fatalf("DecodeValue(1) = (%#v, %v), want on_sale", got, err)
		}
		if got, err := reg.DecodeValue("mall.sale_status", json.Number("0")); err != nil || got != "off_sale" {
			t.Fatalf("DecodeValue(json.Number(0)) = (%#v, %v), want off_sale", got, err)
		}
		if got, err := reg.EncodeValue("mall.sale_status", "on_sale"); err != nil || got != int64(1) {
			t.Fatalf("EncodeValue(on_sale) = (%#v, %v), want int64(1)", got, err)
		}
		if _, err := reg.DecodeValue("mall.sale_status", 99); err == nil {
			t.Fatalf("expected unknown wire enum code 99 to fail")
		}
		if _, err := reg.DecodeValue("mall.sale_status", float64(1)); err == nil {
			t.Fatalf("expected float64 wire enum code to fail")
		}
		if _, err := reg.EncodeValue("mall.sale_status", "deleted"); err == nil {
			t.Fatalf("expected unknown domain enum value to fail")
		}
	})

	t.Run("bool_yn", func(t *testing.T) {
		if got, err := reg.DecodeValue("mall.yn_bool", "Y"); err != nil || got != true {
			t.Fatalf("DecodeValue(Y) = (%#v, %v), want true", got, err)
		}
		if got, err := reg.DecodeValue("mall.yn_bool", "N"); err != nil || got != false {
			t.Fatalf("DecodeValue(N) = (%#v, %v), want false", got, err)
		}
		if got, err := reg.EncodeValue("mall.yn_bool", true); err != nil || got != "Y" {
			t.Fatalf("EncodeValue(true) = (%#v, %v), want Y", got, err)
		}
		if got, err := reg.EncodeValue("mall.yn_bool", false); err != nil || got != "N" {
			t.Fatalf("EncodeValue(false) = (%#v, %v), want N", got, err)
		}
		if _, err := reg.DecodeValue("mall.yn_bool", "true"); err == nil {
			t.Fatalf("expected unmapped wire string to fail")
		}
		if _, err := reg.EncodeValue("mall.yn_bool", "Y"); err == nil {
			t.Fatalf("expected non-bool domain value to fail")
		}
	})

	t.Run("cn_datetime", func(t *testing.T) {
		gotDomain, err := reg.DecodeValue("mall.cn_datetime", "2026-12-30 10:30:00")
		if err != nil || gotDomain != "2026-12-30T10:30:00+08:00" {
			t.Fatalf("DecodeValue(cn_datetime) = (%#v, %v), want 2026-12-30T10:30:00+08:00", gotDomain, err)
		}
		gotWire, err := reg.EncodeValue("mall.cn_datetime", "2026-12-30T10:30:00+08:00")
		if err != nil || gotWire != "2026-12-30 10:30:00" {
			t.Fatalf("EncodeValue(cn_datetime) = (%#v, %v), want 2026-12-30 10:30:00", gotWire, err)
		}
		// Equivalent UTC timestamp converts to Asia/Shanghai wall time.
		gotFromUTC, err := reg.EncodeValue("mall.cn_datetime", "2026-12-30T02:30:00Z")
		if err != nil || gotFromUTC != "2026-12-30 10:30:00" {
			t.Fatalf("EncodeValue(UTC) = (%#v, %v), want 2026-12-30 10:30:00", gotFromUTC, err)
		}
		if _, err := reg.DecodeValue("mall.cn_datetime", "not-a-date"); err == nil {
			t.Fatalf("expected invalid wire datetime to fail")
		}
		if _, err := reg.EncodeValue("mall.cn_datetime", "2026-12-30 10:30:00"); err == nil {
			t.Fatalf("expected non-RFC3339 domain timestamp to fail")
		}
	})

	t.Run("reject_ambiguous_reverse_map", func(t *testing.T) {
		ambiguousPack := &Pack{
			Shared: []Shared{
				{
					ID: "mall.common",
					Codecs: map[string]CodecDef{
						"bad_status": {
							Wire:   "integer",
							Domain: "string",
							Map: map[string]any{
								"1": "on_sale",
								"2": "on_sale",
							},
						},
					},
				},
			},
		}
		if _, err := NewRegistry(ambiguousPack); err == nil {
			t.Fatalf("expected NewRegistry to reject many-to-one ambiguous codec map")
		}
	})

	t.Run("datetime_nano_and_bool_int_map", func(t *testing.T) {
		customPack := &Pack{
			Shared: []Shared{
				{
					ID: "mall.common",
					Codecs: map[string]CodecDef{
						"cn_datetime_ms": {
							Wire:   "string",
							Domain: "timestamp",
							Format: "2006-01-02 15:04:05.000",
							TZ:     "Asia/Shanghai",
						},
						"bool_flag": {
							Wire:   "boolean",
							Domain: "integer",
							Map: map[string]any{
								"true":  1,
								"false": 0,
							},
						},
					},
				},
			},
			Mappings: []Mapping{
				{
					ID:     "mall.custom_wire",
					Object: "mall.custom",
					Fields: map[string]FieldMapping{
						"flag":       {Wire: "is_ok", Codec: "mall.bool_flag", Default: int64(0)},
						"created_at": {Wire: "ctime", Codec: "mall.cn_datetime_ms"},
					},
				},
			},
		}
		customReg, err := NewRegistry(customPack)
		if err != nil {
			t.Fatalf("NewRegistry(customPack): %v", err)
		}
		decTS, err := customReg.DecodeValue("mall.cn_datetime_ms", "2026-12-30 10:30:00.125")
		if err != nil || decTS != "2026-12-30T10:30:00.125+08:00" {
			t.Fatalf("DecodeValue(cn_datetime_ms) = (%#v, %v)", decTS, err)
		}
		encTS, err := customReg.EncodeValue("mall.cn_datetime_ms", "2026-12-30T10:30:00.125+08:00")
		if err != nil || encTS != "2026-12-30 10:30:00.125" {
			t.Fatalf("EncodeValue(cn_datetime_ms) = (%#v, %v)", encTS, err)
		}
		decObj, err := customReg.DecodeObject("mall.custom_wire", map[string]any{
			"ctime": "2026-12-30 10:30:00.125",
		})
		if err != nil || decObj["flag"] != int64(0) {
			t.Fatalf("DecodeObject with Default = (%#v, %v)", decObj, err)
		}
		encObj, err := customReg.EncodeObject("mall.custom_wire", map[string]any{
			"flag": 1,
		})
		if err != nil || encObj["is_ok"] != true {
			t.Fatalf("EncodeObject(bool_flag) = (%#v, %v)", encObj, err)
		}
	})
}

func TestMappingSnowflakePreserved(t *testing.T) {
	reg := loadKpMallRegistry(t)

	// 1874938291047281664 and 1874938291047281665 cannot be distinguished in IEEE-754 float64.
	const snowflakeProdID = "1874938291047281664"
	const snowflakeCatID = "1874938291047281665"

	wireInput := map[string]any{
		"prod_id":     snowflakeProdID,
		"cat_id":      snowflakeCatID,
		"prod_nm":     "纯棉T恤",
		"min_prc":     19900,
		"sale_sts":    1,
		"detail_html": nil,
		"ver":         3,
		"extra_audit": "ignored_unmapped_wire_col",
	}

	domainObj, err := reg.DecodeObject("mall.product_wire", wireInput)
	if err != nil {
		t.Fatalf("DecodeObject: %v", err)
	}
	if domainObj["id"] != snowflakeProdID {
		t.Fatalf("id = %#v, want %q", domainObj["id"], snowflakeProdID)
	}
	if domainObj["category_id"] != snowflakeCatID {
		t.Fatalf("category_id = %#v, want %q", domainObj["category_id"], snowflakeCatID)
	}
	if domainObj["name"] != "纯棉T恤" {
		t.Fatalf("name = %#v, want 纯棉T恤", domainObj["name"])
	}
	if domainObj["price"] != "199.00" {
		t.Fatalf("price = %#v, want \"199.00\"", domainObj["price"])
	}
	if domainObj["status"] != "on_sale" {
		t.Fatalf("status = %#v, want \"on_sale\"", domainObj["status"])
	}
	if val, exists := domainObj["detail_html"]; !exists || val != nil {
		t.Fatalf("explicit nil detail_html should be preserved as nil, got exists=%v val=%#v", exists, val)
	}
	if _, exists := domainObj["cost_price"]; exists {
		t.Fatalf("missing wire field cost_prc must not synthesize zero value for cost_price")
	}

	// Reverse EncodeObject restores exact wire payload for mapped fields.
	encodedWire, err := reg.EncodeObject("mall.product_wire", domainObj)
	if err != nil {
		t.Fatalf("EncodeObject: %v", err)
	}
	if encodedWire["prod_id"] != snowflakeProdID {
		t.Fatalf("encoded prod_id = %#v, want %q", encodedWire["prod_id"], snowflakeProdID)
	}
	if encodedWire["cat_id"] != snowflakeCatID {
		t.Fatalf("encoded cat_id = %#v, want %q", encodedWire["cat_id"], snowflakeCatID)
	}
	if encodedWire["prod_nm"] != "纯棉T恤" {
		t.Fatalf("encoded prod_nm = %#v, want 纯棉T恤", encodedWire["prod_nm"])
	}
	if encodedWire["min_prc"] != int64(19900) {
		t.Fatalf("encoded min_prc = %#v (%T), want int64(19900)", encodedWire["min_prc"], encodedWire["min_prc"])
	}
	if encodedWire["sale_sts"] != int64(1) {
		t.Fatalf("encoded sale_sts = %#v (%T), want int64(1)", encodedWire["sale_sts"], encodedWire["sale_sts"])
	}
	if val, exists := encodedWire["detail_html"]; !exists || val != nil {
		t.Fatalf("encoded explicit nil detail_html should be preserved as nil, got exists=%v val=%#v", exists, val)
	}
	if _, exists := encodedWire["cost_prc"]; exists {
		t.Fatalf("missing domain field cost_price must not synthesize cost_prc")
	}

	// Reject float64 / integer snowflake IDs to prevent silent precision loss.
	badFloatWire := map[string]any{
		"prod_id": float64(1874938291047281664),
	}
	if _, err := reg.DecodeObject("mall.product_wire", badFloatWire); err == nil {
		t.Fatalf("expected DecodeObject to reject float64 prod_id")
	}
	badIntWire := map[string]any{
		"prod_id": int64(1874938291047281664),
	}
	if _, err := reg.DecodeObject("mall.product_wire", badIntWire); err == nil {
		t.Fatalf("expected DecodeObject to reject integer prod_id for snowflake_str")
	}
	if _, err := reg.EncodeObject("mall.product_wire", map[string]any{"id": int64(1)}); err == nil {
		t.Fatalf("expected EncodeObject to reject non-string snowflake id")
	}
}
