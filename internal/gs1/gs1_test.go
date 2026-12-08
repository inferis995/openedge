package gs1

import (
	"bytes"
	"image/png"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestCheckDigit(t *testing.T) {
	for _, c := range []struct {
		body string
		want int
	}{
		{"400638133393", 1},      // EAN-13 4006381333931
		{"0950600013435", 2},     // GTIN-14 09506000134352 (GS1 example)
		{"9638507", 4},           // EAN-8 96385074
		{"03600029145", 2},       // UPC-A 036000291452
		{"10614141123456789", 7}, // SSCC 106141411234567897
	} {
		got, err := CheckDigit(c.body)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("CheckDigit(%s) = %d, want %d", c.body, got, c.want)
		}
	}
}

func TestNormalizeGTIN(t *testing.T) {
	for in, want := range map[string]string{
		"4006381333931":   "04006381333931",
		"96385074":        "00000096385074",
		"036000291452":    "00036000291452",
		"09506000134352":  "09506000134352",
		"4006-381333931":  "04006381333931",
		"400 638 1333931": "04006381333931",
	} {
		got, err := NormalizeGTIN(in)
		if err != nil || got != want {
			t.Errorf("NormalizeGTIN(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"4006381333932", "123", "40063813339A1", ""} {
		if _, err := NormalizeGTIN(bad); err == nil {
			t.Errorf("NormalizeGTIN(%q) accepted", bad)
		}
	}
	if g, _ := CompleteGTIN("400638133393"); g != "4006381333931" {
		t.Errorf("CompleteGTIN: %s", g)
	}
}

func TestSSCC(t *testing.T) {
	s, err := SSCC(1, "0614141", 123456789)
	if err != nil || s != "106141411234567897" {
		t.Fatalf("SSCC = %s, %v", s, err)
	}
	if _, err := SSCC(1, "0614141", 1234567890); err == nil {
		t.Error("a serial too long for the prefix was accepted")
	}
}

func TestParseDateCentury(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{
		"271231": "2027-12-31",
		"760101": "2076-01-01", // +50
		"770101": "1977-01-01", // +51 → past
		"240200": "2024-02-29", // day 00: last of the month
		"250200": "2025-02-28",
	} {
		d, err := ParseDate(in, now)
		if err != nil || d.Format("2006-01-02") != want {
			t.Errorf("ParseDate(%s) = %v, %v; want %s", in, d, err, want)
		}
	}
	for _, bad := range []string{"271331", "270231", "2712"} {
		if _, err := ParseDate(bad, now); err == nil {
			t.Errorf("ParseDate(%s) accepted", bad)
		}
	}
}

func lot() []Element {
	return []Element{{AI: "01", Value: "09506000134352"}, {AI: "10", Value: "ABC123"}, {AI: "17", Value: "271231"}, {AI: "11", Value: "261201"}}
}

func TestStrings(t *testing.T) {
	els := lot()
	if err := Check(els); err != nil {
		t.Fatal(err)
	}
	if h := HRI(els); h != "(01)09506000134352(17)271231(11)261201(10)ABC123" {
		t.Errorf("HRI = %s", h)
	}
	// The variable field goes last: no separator needed at all.
	if s := ElementString(els, GS); s != "0109506000134352172712311126120110ABC123" {
		t.Errorf("element string = %q", s)
	}
	two := append(lot(), Element{AI: "21", Value: "S1"})
	if s := ElementString(two, GS); s != "01095060001343521727123111261201"+"10ABC123\x1d21S1" {
		t.Errorf("element string = %q", s)
	}
	dl, err := DigitalLink("", els)
	if err != nil || dl != "https://id.gs1.org/01/09506000134352/10/ABC123?11=261201&17=271231" {
		t.Errorf("digital link = %s, %v", dl, err)
	}
	dl, _ = DigitalLink("https://qr.example.com/", []Element{{AI: "01", Value: "09506000134352"}, {AI: "10", Value: "L/1+A"}})
	if dl != "https://qr.example.com/01/09506000134352/10/L%2F1%2BA" {
		t.Errorf("escaped digital link = %s", dl)
	}
	if _, err := DigitalLink("", []Element{{AI: "10", Value: "X"}}); err == nil {
		t.Error("a digital link without a primary key was built")
	}
}

func TestValidate(t *testing.T) {
	for _, bad := range [][]Element{
		{{AI: "01", Value: "09506000134353"}},            // check digit
		{{AI: "01", Value: "9506000134352"}},             // length
		{{AI: "10", Value: "ABCDEFGHIJKLMNOPQRSTU"}},     // 21 > 20
		{{AI: "10", Value: "LOTTO#1"}},                   // # not in set 82
		{{AI: "17", Value: "271340"}},                    // month
		{{AI: "99", Value: "X"}},                         // unknown
		{{AI: "10", Value: "A"}, {AI: "10", Value: "B"}}, // twice
		{{AI: "3103", Value: "12A456"}},                  // digits
	} {
		if err := Check(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	els := []Element{{AI: "17", Value: "271231"}}
	if err := Check(els); err != nil || els[0].Date != "2027-12-31" || els[0].Title != "USE BY or EXPIRY" {
		t.Errorf("%+v %v", els[0], err)
	}
}

func TestParse(t *testing.T) {
	want := "(01)09506000134352(11)261201(17)271231(10)ABC123"
	for _, in := range []string{
		"https://id.gs1.org/01/09506000134352/10/ABC123?17=271231&11=261201",
		"https://example.com/products/01/9506000134352/10/ABC123?11=261201&17=271231&linkType=all",
		"https://example.com/gtin/09506000134352/lot/ABC123?exp=271231&11=261201",
		"(01)09506000134352(17)271231(11)261201(10)ABC123",
		"(01)09506000134352(10)ABC123(17)271231(11)261201",
		"]d20109506000134352172712311126120110ABC123",
		"]C10109506000134352" + "10ABC123\x1d" + "17271231" + "11261201",
		"\x1d0109506000134352" + "10ABC123\x1d" + "17271231" + "11261201",
	} {
		els, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%q): %v", in, err)
			continue
		}
		if h := HRI(canonical(els)); h != want {
			t.Errorf("Parse(%q) = %s", in, h)
		}
	}
	// A bracket in a value.
	els, err := Parse("(01)09506000134352(10)A(1)B(17)271231")
	if err != nil || len(els) != 3 || els[1].Value != "A(1)B" {
		t.Errorf("bracket in a value: %+v %v", els, err)
	}
	for _, bad := range []string{"", "https://example.com/no/key", "(01)123", "0109506000134353", "9912345", "https://id.gs1.org/01/09506000134352/10"} {
		if _, perr := Parse(bad); perr == nil {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
	// Round trip through the raw string with GS.
	two := append(lot(), Element{AI: "21", Value: "S1"}, Element{AI: "3103", Value: "001250"})
	back, err := Parse(ElementString(two, GS))
	if err != nil || HRI(canonical(back)) != HRI(canonical(two)) {
		t.Errorf("round trip: %s ≠ %s (%v)", HRI(back), HRI(two), err)
	}
}

func TestRender(t *testing.T) {
	dl, _ := DigitalLink("", lot())
	b, err := QRPNG(dl, 300)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != 300 {
		t.Fatalf("QR: %v %v", err, img)
	}
	b, err = GS1128PNG(lot(), 400, 80)
	if err != nil {
		t.Fatal(err)
	}
	if img, err = png.Decode(bytes.NewReader(b)); err != nil || img.Bounds().Dy() != 80 {
		t.Fatalf("GS1-128: %v", err)
	}
	long := append(lot(), Element{AI: "21", Value: strings.Repeat("9", 20)}, Element{AI: "400", Value: strings.Repeat("A", 20)})
	if _, err := GS1128PNG(long, 400, 80); err == nil {
		t.Error("a GS1-128 over 48 characters was drawn")
	}
	if !strings.HasPrefix(DataURL(b), "data:image/png;base64,") {
		t.Error("data URL")
	}
}

func canonical(els []Element) []Element {
	out := append([]Element(nil), els...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].AI < out[j].AI })
	return out
}
