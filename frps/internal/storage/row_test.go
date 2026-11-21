package storage

import (
	"testing"
	"time"
)

func TestRowValueMatchesCaseInsensitiveKey(t *testing.T) {
	row := Row{"Created_At": "value"}

	value, ok := RowValue(row, "created_at")
	if !ok || value != "value" {
		t.Fatalf("unexpected case-insensitive lookup: %#v %t", value, ok)
	}
	if _, ok := RowValue(row, "missing"); ok {
		t.Fatal("unexpected match for missing key")
	}
}

func TestRowStringHandlesSupportedTypes(t *testing.T) {
	moment := time.Date(2026, 11, 20, 12, 30, 45, 123456000, time.UTC)
	row := Row{
		"text":    "value",
		"bytes":   []byte("bytes"),
		"moment":  moment,
		"number":  42,
		"nil":     nil,
		"byteRow": []byte("row-value"),
	}

	tests := []struct {
		key  string
		want string
	}{
		{"text", "value"},
		{"bytes", "bytes"},
		{"moment", "2026-11-20 12:30:45.123456"},
		{"number", "42"},
		{"nil", ""},
		{"missing", ""},
	}
	for _, test := range tests {
		if got := RowString(row, test.key); got != test.want {
			t.Fatalf("RowString(%q) = %q want %q", test.key, got, test.want)
		}
	}
}

func TestRowTimeStringTrimsTextAndFormatsTime(t *testing.T) {
	moment := time.Date(2026, 11, 20, 12, 30, 45, 0, time.UTC)
	row := Row{
		"text":   "  2026-11-20 12:30:45.000000  ",
		"bytes":  []byte("\t2026-11-20 12:30:45.000000\n"),
		"moment": moment,
	}

	if got := RowTimeString(row, "text"); got != "2026-11-20 12:30:45.000000" {
		t.Fatalf("unexpected trimmed string: %q", got)
	}
	if got := RowTimeString(row, "bytes"); got != "2026-11-20 12:30:45.000000" {
		t.Fatalf("unexpected trimmed bytes: %q", got)
	}
	if got := RowTimeString(row, "moment"); got != "2026-11-20 12:30:45.000000" {
		t.Fatalf("unexpected formatted time: %q", got)
	}
}

func TestRowInt64AcceptsNumericTypes(t *testing.T) {
	row := Row{
		"int":     int(7),
		"int64":   int64(-9),
		"uint":    uint(11),
		"bool":    true,
		"float":   float64(13.9),
		"text":    " 15 ",
		"bytes":   []byte("17"),
		"nil":     nil,
		"missing": nil,
	}

	tests := []struct {
		key  string
		want int64
	}{
		{"int", 7},
		{"int64", -9},
		{"uint", 11},
		{"bool", 1},
		{"float", 13},
		{"text", 15},
		{"bytes", 17},
		{"nil", 0},
		{"missing", 0},
	}
	for _, test := range tests {
		got, err := RowInt64(row, test.key)
		if err != nil {
			t.Fatalf("RowInt64(%q) error: %v", test.key, err)
		}
		if got != test.want {
			t.Fatalf("RowInt64(%q) = %d want %d", test.key, got, test.want)
		}
	}
}

func TestRowInt64RejectsInvalidValues(t *testing.T) {
	row := Row{
		"text":  "not-a-number",
		"slice": []int{1},
	}

	if _, err := RowInt64(row, "text"); err == nil {
		t.Fatal("expected parse error for non-numeric text")
	}
	if _, err := RowInt64(row, "slice"); err == nil {
		t.Fatal("expected error for unsupported type")
	}
}

func TestRowBoolAcceptsNumericAndTextForms(t *testing.T) {
	row := Row{
		"one":     int64(1),
		"zero":    int64(0),
		"true":    "true",
		"false":   "false",
		"yes":     []byte("yes"),
		"no":      "no",
		"empty":   "",
		"invalid": "maybe",
	}

	tests := []struct {
		key  string
		want bool
	}{
		{"one", true},
		{"zero", false},
		{"true", true},
		{"false", false},
		{"yes", true},
		{"no", false},
		{"empty", false},
	}
	for _, test := range tests {
		got, err := RowBool(row, test.key)
		if err != nil {
			t.Fatalf("RowBool(%q) error: %v", test.key, err)
		}
		if got != test.want {
			t.Fatalf("RowBool(%q) = %t want %t", test.key, got, test.want)
		}
	}

	if _, err := RowBool(row, "invalid"); err == nil {
		t.Fatal("expected error for invalid boolean text")
	}
}

func TestParseTimestampAcceptsKnownLayouts(t *testing.T) {
	moment := time.Date(2026, 11, 20, 12, 30, 45, 123456000, time.UTC)

	tests := []struct {
		name  string
		value string
		want  time.Time
	}{
		{"timestamp layout", "2026-11-20 12:30:45.123456", moment},
		{"rfc3339 nano", "2026-11-20T12:30:45.123456Z", moment},
		{"second layout", "2026-11-20 12:30:45", time.Date(2026, 11, 20, 12, 30, 45, 0, time.UTC)},
		{"padded", "  2026-11-20 12:30:45  ", time.Date(2026, 11, 20, 12, 30, 45, 0, time.UTC)},
		{"empty", "", time.Time{}},
		{"invalid", "not-a-time", time.Time{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := ParseTimestamp(test.value)
			if !got.Equal(test.want) {
				t.Fatalf("ParseTimestamp(%q) = %s want %s", test.value, got, test.want)
			}
			if !got.IsZero() && got.Location() != time.UTC {
				t.Fatalf("expected UTC location, got %s", got.Location())
			}
		})
	}
}

func TestRowTimeHandlesSupportedValues(t *testing.T) {
	moment := time.Date(2026, 11, 20, 12, 30, 45, 123456000, time.UTC)
	row := Row{
		"moment":  moment.In(time.FixedZone("UTC+8", 8*60*60)),
		"string":  "2026-11-20 12:30:45.123456",
		"bytes":   []byte("2026-11-20T12:30:45.123456Z"),
		"second":  "2026-11-20 12:30:45",
		"number":  42,
		"nil":     nil,
		"empty":   "",
		"invalid": "not-a-time",
	}

	if got := RowTime(row, "moment"); !got.Equal(moment) || got.Location() != time.UTC {
		t.Fatalf("RowTime(moment) = %s want %s in UTC", got, moment)
	}
	if got := RowTime(row, "string"); !got.Equal(moment) {
		t.Fatalf("RowTime(string) = %s want %s", got, moment)
	}
	if got := RowTime(row, "bytes"); !got.Equal(moment) {
		t.Fatalf("RowTime(bytes) = %s want %s", got, moment)
	}
	if got := RowTime(row, "second"); !got.Equal(moment.Truncate(time.Second)) {
		t.Fatalf("RowTime(second) = %s want %s", got, moment.Truncate(time.Second))
	}
	if got := RowTime(row, "number"); !got.IsZero() {
		t.Fatalf("RowTime(number) = %s want zero", got)
	}
	for _, key := range []string{"nil", "empty", "invalid", "missing"} {
		if got := RowTime(row, key); !got.IsZero() {
			t.Fatalf("RowTime(%q) = %s want zero", key, got)
		}
	}
}
