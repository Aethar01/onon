package config

import (
	"math"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// Every number given to Lua stays as it was given, whatever is given after it.
func TestLuaNumbersKeepTheirValues(t *testing.T) {
	var numbers luaNumbers
	var values []lua.LValue
	want := func(i int) float64 { return float64(i%700)*0.25 - 40 }
	for i := range 5000 {
		values = append(values, numbers.value(want(i)))
	}
	for i, v := range values {
		if n, ok := v.(lua.LNumber); !ok || float64(n) != want(i) {
			t.Fatalf("number %d is %v, want %v", i, v, want(i))
		}
	}
	if n := numbers.value(math.NaN()).(lua.LNumber); !math.IsNaN(float64(n)) {
		t.Fatalf("NaN became %v", n)
	}
	if n := numbers.value(math.Copysign(0, -1)).(lua.LNumber); !math.Signbit(float64(n)) {
		t.Fatal("-0 became 0")
	}
}
