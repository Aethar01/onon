package config

import (
	"math"
	"unsafe"

	lua "github.com/yuin/gopher-lua"
)

// luaNumbers gives numbers to Lua. Go allocates each number made a
// lua.LValue, which draw functions would have it do thousands of times a
// second. Most are the same from one frame to the next, so those given last
// are kept, and the others are made in blocks, as gopher-lua makes those its
// scripts work out.
type luaNumbers struct {
	last  [256]lua.LValue // by their hash
	block []lua.LNumber
}

func (n *luaNumbers) value(v float64) lua.LValue {
	bits := math.Float64bits(v)
	last := &n.last[bits*0x9e3779b97f4a7c15>>56]
	if number, ok := (*last).(lua.LNumber); ok && math.Float64bits(float64(number)) == bits {
		return *last
	}
	if len(n.block) == 0 {
		n.block = make([]lua.LNumber, 128)
	}
	number := &n.block[0]
	n.block = n.block[1:]
	*number = lua.LNumber(v)
	// An interface is its type and a pointer to its value, here one of the
	// block's, which is never written again.
	value := lua.LValue(lua.LNumber(0))
	(*[2]unsafe.Pointer)(unsafe.Pointer(&value))[1] = unsafe.Pointer(number)
	*last = value
	return value
}

// push2 returns two numbers from a function called by Lua.
func (n *luaNumbers) push2(L *lua.LState, a, b float64) int {
	L.Push(n.value(a))
	L.Push(n.value(b))
	return 2
}
