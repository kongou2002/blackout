package jsjson

import (
	"math"
	"testing"
)

// Expected strings are what Node's JSON.stringify / Number() produce.
func TestNumberString(t *testing.T) {
	for f, want := range map[float64]string{
		0: "0", math.Copysign(0, -1): "0", 1: "1", -1.5: "-1.5", 0.30000000000000004: "0.30000000000000004", 1e21: "1e+21",
		1e20: "100000000000000000000", 123456789012345680000: "123456789012345680000", 1e-6: "0.000001", 1e-7: "1e-7",
		1.5e-10: "1.5e-10", 1797102000: "1797102000", 5e-324: "5e-324", 1.7976931348623157e308: "1.7976931348623157e+308",
		2.5e21: "2.5e+21", 4527.123456789: "4527.123456789",
	} {
		if got := NumberString(f); got != want {
			t.Errorf("NumberString(%v) = %s want %s", f, got, want)
		}
	}
}

func TestToNumber(t *testing.T) {
	for in, want := range map[string]float64{"": 0, " 12.5 ": 12.5, "0x10": 16, "1e3": 1000, ".5": 0.5, "5.": 5, "abc": math.NaN(),
		"Infinity": math.Inf(1), "-0": 0, "1_000": math.NaN(), "0b101": 5, "1e": math.NaN(), "+3": 3} {
		got := ToNumber(in)
		if !(got == want || (math.IsNaN(got) && math.IsNaN(want))) {
			t.Errorf("Number(%q) = %v want %v", in, got, want)
		}
	}
	if ToNumber(nil) != 0 || !math.IsNaN(ToNumber(Undef)) || ToNumber(true) != 1 {
		t.Error("Number of null/undefined/true")
	}
}

func TestRoundTrip(t *testing.T) {
	for in, want := range map[string]string{
		`{"b":1,"a":[1.0,2e2,-0,null,true],"c":"x y\/<>&\u0001\t"}`: `{"b":1,"a":[1,200,0,null,true],"c":"x` + " " + `y/<>&\u0001\t"}`,
		`{"z":1,"10":2,"2":3,"a":4}`:                                `{"2":3,"10":2,"z":1,"a":4}`,
		`{"a":1,"b":2,"a":3}`:                                       `{"a":3,"b":2}`,
		`"😀 \ud83d x \udc00"`:                                       `"😀 \ud83d x \udc00"`,
		`[1e400, -1e400]`:                                           `[null,null]`,
	} {
		v, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := string(Stringify(v)); got != want {
			t.Errorf("%s -> %s want %s", in, got, want)
		}
	}
	o := Obj("a", 1.0, "u", Undef, "b", []any{Undef})
	if got := string(Stringify(o)); got != `{"a":1,"b":[null]}` {
		t.Errorf("undefined handling: %s", got)
	}
	for _, bad := range []string{`{`, `[1,]`, `01`, `"\x"`, `tru`, `1 2`, "\"a\nb\""} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestDecodeUTF8(t *testing.T) {
	if got := string(DecodeUTF8([]byte("\xEF\xBB\xBFa\xE2\x82b\xFFc"))); got != "a�b�c" {
		t.Errorf("got %q", got)
	}
}
