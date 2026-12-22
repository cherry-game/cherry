package cherryString

import (
	"fmt"
	"testing"
)

func TestToInt32(t *testing.T) {
	str1 := ToString(2122003)
	v, ok := ToInt(str1)
	fmt.Println(v, ok)
}

func TestToString(t *testing.T) {
	var valueString = "bbb"
	fmt.Println(ToString(valueString))

	var valueInt = 333
	fmt.Println(ToString(valueInt))

	var valueInt32 int32 = 333
	fmt.Println(ToString(valueInt32))

	var valueInt64 int64 = 333
	fmt.Println(ToString(valueInt64))

	var valueUint uint = 333
	fmt.Println(ToString(valueUint))

	var valueUint32 uint32 = 333
	fmt.Println(ToString(valueUint32))

	var valueUint64 uint64 = 333
	fmt.Println(ToString(valueUint64))

	var valueUint8 uint8 = 10
	fmt.Println(ToString(valueUint8))
}

func TestToInt64(t *testing.T) {
	str := "actorPlayer.1"
	v, e := ToInt64(str)
	fmt.Println(v, e)

}

func TestToUint32Uint64(t *testing.T) {
	if v, ok := ToUint32("123"); !ok || v != 123 {
		t.Fatalf("ToUint32 = %d, %v", v, ok)
	}
	if v, ok := ToUint32("x", 7); ok || v != 7 {
		t.Fatalf("ToUint32 default = %d, %v", v, ok)
	}
	if v, ok := ToUint64("18446744073709551615"); !ok || v != 18446744073709551615 {
		t.Fatalf("ToUint64 = %d, %v", v, ok)
	}
	if v := ToUint64D("bad", 9); v != 9 {
		t.Fatalf("ToUint64D default = %d", v)
	}
	if v := ToUint32D("42"); v != 42 {
		t.Fatalf("ToUint32D = %d", v)
	}
}

func TestToBoolFloat(t *testing.T) {
	if v, ok := ToBool("true"); !ok || !v {
		t.Fatalf("ToBool = %v, %v", v, ok)
	}
	if v, ok := ToBool("bad", true); ok || !v {
		t.Fatalf("ToBool default = %v, %v", v, ok)
	}
	if v := ToBoolD("1"); !v {
		t.Fatal("ToBoolD = false")
	}
	if v, ok := ToFloat32("1.5"); !ok || v != 1.5 {
		t.Fatalf("ToFloat32 = %v, %v", v, ok)
	}
	if v := ToFloat32D("bad", 2.5); v != 2.5 {
		t.Fatalf("ToFloat32D default = %v", v)
	}
	if v, ok := ToFloat64("2.25"); !ok || v != 2.25 {
		t.Fatalf("ToFloat64 = %v, %v", v, ok)
	}
	if v := ToFloat64D("bad", 3.5); v != 3.5 {
		t.Fatalf("ToFloat64D default = %v", v)
	}
}

func TestToStringValues(t *testing.T) {
	cases := []struct {
		value any
		want  string
	}{
		{int8(-1), "-1"},
		{int16(2), "2"},
		{uint8(10), "10"},
		{uint16(11), "11"},
		{uint64(18446744073709551615), "18446744073709551615"},
		{float32(1.5), "1.5"},
		{float64(2.25), "2.25"},
		{true, "true"},
	}
	for _, tc := range cases {
		if got := ToString(tc.value); got != tc.want {
			t.Fatalf("ToString(%v) = %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestSplitIndex(t *testing.T) {
	if _, ok := SplitIndex("a,b", ",", -1); ok {
		t.Fatal("negative index must not be found")
	}
	if v, ok := SplitIndex("a,b", ",", 1); !ok || v != "b" {
		t.Fatalf("SplitIndex = %q, %v", v, ok)
	}
}
